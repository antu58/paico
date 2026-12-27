package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func telemetryPtr[T any](v T) *T { return &v }

func Test660OfflineCodexExpiry(t *testing.T) {
	var row map[string]json.RawMessage
	must(json.Unmarshal([]byte(`{"enabled":true,"engine":"codex","quota":{"updated_at":"2020-01-01T00:00:00Z","windows":[{"name":"5小时窗口","used_percent":0}]}}`), &row))
	cleanAgentRow(row, "user")
	if row["quota"] != nil {
		t.Fatal("offline Codex quota persisted without reset")
	}
}

func Test665CloudQuotaHiddenEvenWithCachedNode(t *testing.T) {
	for _, engine := range []string{"agy", "codex"} {
		for _, node := range []string{"cloud", "desktop"} {
			row := map[string]json.RawMessage{"node_id": mustJSON(node), "device_type": mustJSON("server"), "agents": mustJSON([]any{map[string]any{"enabled": true, "engine": engine, "quota": map[string]any{"updated_at": time.Now(), "windows": []any{map[string]any{"name": "5小时窗口", "used_percent": 27}}}}})}
			cleanNodeRow(row)
			if strings.Contains(string(row["agents"]), "used_percent") != (node == "desktop") {
				t.Fatalf("wrong quota visibility: %s %s", node, engine)
			}
		}
	}
}

func TestHomeMetricsPrivate(t *testing.T) {
	for _, typ := range []string{"ios", "android", "cloud", "server", "desktop"} {
		for _, owner := range []bool{true, false} {
			row := map[string]json.RawMessage{"device_type": mustJSON(typ), "owned": mustJSON(owner), "metrics": mustJSON(map[string]any{"user_home": "/Users/demo", "working_folders": []string{"/demo"}})}
			cleanNodeRow(row)
			if len(row["working_folders"]) > 0 || strings.Contains(string(row["metrics"]), "/demo") {
				t.Fatal(typ, owner)
			}
		}
	}
}

func TestTelemetryValidation(t *testing.T) {
	m := &protocol.NodeMetrics{CPUPercent: telemetryPtr(0.0), GPUPercent: telemetryPtr(102.0), DiskUsedBytes: telemetryPtr(uint64(90)), DiskTotalBytes: telemetryPtr(uint64(100)), Scope: "shared"}
	for _, typ := range []string{"ios", "android", ""} {
		if cleanMetrics(m, typ) != nil {
			t.Fatalf("unexpected metrics for %s", typ)
		}
	}
	got := cleanMetrics(m, "desktop")
	if got == nil || got.CPUPercent == nil || *got.CPUPercent != 0 || got.GPUPercent != nil || got.Scope != "user" {
		t.Fatalf("invalid cleaned metrics: %+v", got)
	}
	if got = cleanMetrics(m, "cloud"); got.Scope != "shared" {
		t.Fatal("cloud host metrics must be shared")
	}
	now := time.Now()
	q := &protocol.AgentQuota{Windows: []protocol.QuotaWindow{{Name: "missing use"}, {Name: "expired", UsedPercent: telemetryPtr(30.0), ResetsAt: telemetryPtr(now.Add(-time.Hour))}, {Name: "7天窗口", UsedPercent: telemetryPtr(0.0)}}}
	clean := cleanQuota(q, "user", now)
	if clean == nil || len(clean.Windows) != 1 || *clean.Windows[0].UsedPercent != 0 {
		t.Fatalf("invalid cleaned quota: %+v", clean)
	}
	var row map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"device_type":"android","metrics":{"cpu_percent":10},"agents":[{"enabled":true,"quota":{"windows":[{"name":"weekly","used_percent":1}]}}]}`), &row); err != nil {
		t.Fatal(err)
	}
	cleanNodeRow(row)
	if _, ok := row["metrics"]; ok || strings.Contains(string(row["agents"]), `"quota"`) {
		t.Fatal("mobile telemetry exposed")
	}
}

func TestTelemetryQuotaGroups(t *testing.T) {
	for _, tc := range []struct {
		label, group, name, wantGroup, wantName string
		invalid                                 bool
	}{
		{label: "grouped", group: "  Gemini Models  ", name: "7天窗口", wantGroup: "Gemini Models", wantName: "7天窗口"},
		{label: "legacy weekly", name: "Gemini Models · 7天窗口", wantGroup: "Gemini Models", wantName: "7天窗口"},
		{label: "legacy five hour", name: "Claude and GPT models · 5小时窗口", wantGroup: "Claude and GPT models", wantName: "5小时窗口"},
		{label: "explicit group wins", group: "Model group", name: "Custom · Window", wantGroup: "Model group", wantName: "Custom · Window"},
		{label: "ungrouped", name: "7天窗口", wantName: "7天窗口"},
		{label: "blank group", group: "  ", name: "5小时窗口", wantName: "5小时窗口"},
		{label: "128 bytes after trim", group: " " + strings.Repeat("g", 128) + " ", name: "7天窗口", wantGroup: strings.Repeat("g", 128), wantName: "7天窗口"},
		{label: "129 bytes", group: strings.Repeat("g", 129), name: "7天窗口", invalid: true},
		{label: "multibyte overflow", group: strings.Repeat("组", 43), name: "7天窗口", invalid: true},
		{label: "legacy group overflow", name: strings.Repeat("g", 129) + " · 7天窗口", invalid: true},
		{label: "NUL group", group: "Model\x00group", name: "7天窗口", invalid: true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			q := &protocol.AgentQuota{Windows: []protocol.QuotaWindow{{Group: tc.group, Name: tc.name, UsedPercent: telemetryPtr(20.0)}}}
			clean := cleanQuota(q, "user", time.Now())
			if tc.invalid {
				if clean != nil {
					t.Fatalf("invalid group retained: %+v", clean)
				}
				return
			}
			if clean == nil || len(clean.Windows) != 1 || clean.Windows[0].Group != tc.wantGroup || clean.Windows[0].Name != tc.wantName || *clean.Windows[0].UsedPercent != 20 {
				t.Fatalf("incorrect cleaned quota: %+v", clean)
			}
			body, err := json.Marshal(clean.Windows[0])
			if err != nil {
				t.Fatal(err)
			}
			var row map[string]json.RawMessage
			if err := json.Unmarshal(body, &row); err != nil {
				t.Fatal(err)
			}
			if _, present := row["group"]; present != (tc.wantGroup != "") {
				t.Fatalf("incorrect optional group: %s", row["group"])
			}
		})
	}
}

// Isolated schema with a real WS registration/heartbeat and both dashboard
// endpoints. Set SKIFF_TEST_DATABASE_URL to a disposable PostgreSQL DB.
func TestNodeTelemetryHeartbeatAndWorkspace(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for PostgreSQL integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "telemetry_test_" + id()
	if _, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	user, subject := id(), "telemetry-test-user"
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,device_type) VALUES($1,'device',$2,'Desktop',false,'desktop')`, user, subject)
	exec(ctx, db, `INSERT INTO node_agents(user_id,node_id,id,engine,name) VALUES($1,'device',$2,'codex','Codex'),($1,'device',$3,'agy','Agy'),($1,'device',$4,'claude','Claude')`, user, id(), id(), id())
	a := &app{db: db, root: t.TempDir(), nodes: map[string]*nodeConn{}}

	p := actor{UserID: user, Subject: subject, Expires: time.Now().Add(time.Hour)}
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recoverHTTP(http.HandlerFunc(a.nodeSocket)).ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	}))
	defer wsServer.Close()
	connect := func(nid, typ, osVersion string, engines []string, metrics *protocol.NodeMetrics, quotas map[string]*protocol.AgentQuota) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(wsServer.URL, "http", "ws", 1), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		registration := protocol.Message{Type: "register", UserID: user, NodeID: nid, Name: typ, OSVersion: osVersion, Engines: engines, Capabilities: &protocol.DeviceCapabilities{DeviceType: typ, SupportsAgents: len(engines) > 0, MCPCapabilities: json.RawMessage(`[]`)}, Metrics: metrics, AgentQuotas: quotas}
		if typ == "desktop" {
			registration.HostProtocol = 1
		}
		must(ws.WriteJSON(registration))
		if typ == "desktop" {
			readHostRegistration(t, ws)
		} else if readAgentProbeFrame(t, ws).Type != "registered" {
			t.Fatal("mobile registration failed")
		}
		return ws
	}
	now := time.Now().UTC()
	m := &protocol.NodeMetrics{CPUPercent: telemetryPtr(0.0), DiskUsedBytes: telemetryPtr(uint64(86)), DiskTotalBytes: telemetryPtr(uint64(117)), SampledAt: &now}
	q := &protocol.AgentQuota{Windows: []protocol.QuotaWindow{{Name: "7天窗口", UsedPercent: telemetryPtr(10.0), ResetsAt: telemetryPtr(now.Add(time.Hour))}}, UpdatedAt: &now}
	agyQuota := &protocol.AgentQuota{Windows: []protocol.QuotaWindow{{Group: "Gemini Models", Name: "5小时窗口", UsedPercent: telemetryPtr(14.0), ResetsAt: telemetryPtr(now.Add(time.Hour))}}, UpdatedAt: &now}
	ws := connect("device", "desktop", "Ubuntu 24.04.1 LTS", []string{"codex", "agy"}, m, map[string]*protocol.AgentQuota{"codex": q, "agy": agyQuota})
	defer ws.Close()
	mobile := connect("mobile", "ios", "iOS 26.2", nil, m, nil)
	defer mobile.Close()

	heartbeat := func(metrics *protocol.NodeMetrics, quotas map[string]*protocol.AgentQuota) {
		t.Helper()
		if err := ws.WriteJSON(protocol.Message{Type: "heartbeat", Metrics: metrics, AgentQuotas: quotas}); err != nil {
			t.Fatal(err)
		}
		var reply protocol.Message
		if err := ws.ReadJSON(&reply); err != nil || reply.Type != "heartbeat" {
			t.Fatalf("heartbeat not acknowledged %+v %v", reply, err)
		}
	}
	m.Disks = []protocol.Disk{{ID: "vol-0123456789abcdef12345678", Name: "System", TotalBytes: 100, UsedBytes: telemetryPtr(int64(40)), FreeBytes: telemetryPtr(int64(60))}}
	m.CPUPercent = telemetryPtr(91.0)
	q.Windows[0].UsedPercent = telemetryPtr(22.0)
	heartbeat(m, map[string]*protocol.AgentQuota{"codex": q, "agy": agyQuota, "claude": q})
	if !exists(ctx, db, `SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device' AND (metrics->>'cpu_percent')::numeric=91`, user) || !exists(ctx, db, `SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='device' AND engine='codex' AND (quota->'windows'->0->>'used_percent')::numeric=22`, user) {
		t.Fatal("heartbeat telemetry was not persisted")
	}
	if !exists(ctx, db, `SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='device' AND engine='agy' AND quota->'windows'->0->>'group'='Gemini Models' AND quota->'windows'->0->>'name'='5小时窗口'`, user) {
		t.Fatal("grouped quota not persisted")
	}
	if exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='device' AND engine='claude' AND quota IS NOT NULL", user) {
		t.Fatal("unadvertised agent quota persisted")
	}
	read := func(handler http.HandlerFunc) []byte {
		t.Helper()
		req := httptest.NewRequest("GET", "/", nil).WithContext(context.WithValue(ctx, contextKey{}, p))
		w := httptest.NewRecorder()
		recoverHTTP(handler).ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("API returned %d %s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	verify := func(data []byte, cleared bool) {
		t.Helper()
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(data, &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			var nid string
			_ = json.Unmarshal(row["node_id"], &nid)
			switch nid {
			case "cloud":
				t.Fatal("cloud node projected without registration")
			case "mobile":
				if string(row["os_version"]) != `"iOS 26.2"` {
					t.Fatalf("new WS registration OS version: %s", row["os_version"])
				}
				if _, ok := row["metrics"]; ok {
					t.Fatal("mobile metrics exposed")
				}
			case "device":
				if len(row["working_folders"]) > 0 || strings.Contains(string(row["metrics"]), "working_folders") {
					t.Fatal("working folder projection mismatch", string(row["working_folders"]))
				}
				if string(row["os_version"]) != `"Ubuntu 24.04.1 LTS"` {
					t.Fatalf("existing WS registration OS version: %s", row["os_version"])
				}
				if cleared {
					if _, ok := row["metrics"]; ok || strings.Contains(string(row["agents"]), `"quota"`) {
						t.Fatal("unavailable telemetry was retained")
					}
				} else {
					var got protocol.NodeMetrics
					if json.Unmarshal(row["metrics"], &got) != nil || len(got.Disks) != len(m.Disks) || !got.Disks[0].Valid() {
						t.Fatal("disk projection missing")
					}
					if !strings.Contains(string(row["metrics"]), `"cpu_percent":91`) || !strings.Contains(string(row["agents"]), `"used_percent":22`) {
						t.Fatalf("device telemetry absent: %s %s", row["metrics"], row["agents"])
					}
					var agents []struct {
						Engine string               `json:"engine"`
						Quota  *protocol.AgentQuota `json:"quota"`
					}
					if err := json.Unmarshal(row["agents"], &agents); err != nil {
						t.Fatal(err)
					}
					found := false
					for _, agent := range agents {
						if agent.Engine == "agy" {
							found = true
							if agent.Quota == nil || len(agent.Quota.Windows) != 1 || agent.Quota.Windows[0].Group != "Gemini Models" || agent.Quota.Windows[0].Name != "5小时窗口" {
								t.Fatalf("grouped quota absent: %+v", agent.Quota)
							}
						}
					}
					if !found {
						t.Fatal("agy agent absent")
					}
				}
			}
		}
	}
	verify(read(a.agents), false)
	// A previously persisted snapshot must also expose normalized fields on read.
	exec(ctx, db, `UPDATE node_agents SET quota=jsonb_set(quota #- '{windows,0,group}', '{windows,0,name}', '"Gemini Models · 5小时窗口"') WHERE user_id=$1 AND node_id='device' AND engine='agy'`, user)
	verify(read(a.agents), false)
	var workspace map[string]json.RawMessage
	if err := json.Unmarshal(read(a.workspaceSnapshot), &workspace); err != nil {
		t.Fatal(err)
	}
	verify(workspace["nodes"], false)
	detail := func() input {
		var row input
		must(json.Unmarshal(read(func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("nodeId", "device")
			a.agents(w, r)
		}), &row))
		return row
	}
	revision := detail().str("host_revision")
	count := func() int {
		var n int
		must(db.QueryRowContext(ctx, `SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id='device'`, user).Scan(&n))
		return n
	}
	before := count()
	m.Disks = append(m.Disks, protocol.Disk{ID: "vol-123456789abcdef123456789", Name: "External", TotalBytes: 900, UsedBytes: telemetryPtr(int64(0)), FreeBytes: telemetryPtr(int64(900))})
	heartbeat(m, nil)
	after := detail()
	var delta input
	must(json.Unmarshal(read(func(w http.ResponseWriter, r *http.Request) {
		r.URL.RawQuery = "since=" + url.QueryEscape(input(workspace).str("cursor"))
		a.workspaceDelta(w, r)
	}), &delta))
	verify(delta["nodes"], false)
	if !strings.Contains(string(delta["nodes"]), "External") {
		t.Fatal("hotplug event did not invalidate workspace nodes")
	}
	if count() != before+1 || revision == "" || after.str("host_revision") != revision || !strings.Contains(string(after["metrics"]), "External") {
		t.Fatal("hotplug must invalidate just the node without changing host revision")
	}
	heartbeat(m, nil)
	if count() != before+1 {
		t.Fatal("unchanged sample emitted a redundant event")
	}
	m.Disks = m.Disks[:1]
	heartbeat(m, nil)
	if count() != before+2 || strings.Contains(string(detail()["metrics"]), "External") {
		t.Fatal("detached volume retained")
	}
	heartbeat(&protocol.NodeMetrics{}, map[string]*protocol.AgentQuota{"codex": nil, "agy": nil})
	verify(read(a.agents), true)
	// Wait for the real disconnect transaction before dropping the isolated
	// schema; closing the client socket alone does not wait for its server handler.
	ws.Close()
	mobile.Close()
	deadline := time.Now().Add(3 * time.Second)
	for exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id IN ('device','mobile') AND online", user) {
		if time.Now().After(deadline) {
			t.Fatal("test node disconnect did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServerDiskInventory(t *testing.T) {
	root := protocol.Disk{ID: "vol-111111111111111111111111", Name: "System", TotalBytes: 100, UsedBytes: telemetryPtr(int64(70)), FreeBytes: telemetryPtr(int64(30))}
	data := root
	data.ID, data.Name = "vol-222222222222222222222222", "Disk 2"
	raw := mustJSON(protocol.NodeMetrics{Disks: []protocol.Disk{root, root, data}})
	row := map[string]json.RawMessage{"device_type": mustJSON("server"), "owned": mustJSON(true), "metrics": raw}
	cleanNodeRow(row)
	var got protocol.NodeMetrics
	if json.Unmarshal(row["metrics"], &got) != nil || len(got.Disks) != 2 || got.Disks[1].ID != data.ID {
		t.Fatal("missing or duplicated server volumes")
	}
	row["owned"], row["metrics"] = mustJSON(false), raw
	cleanNodeRow(row)
	if strings.Contains(string(row["metrics"]), "vol-") {
		t.Fatal("inventory exposed to non-owner")
	}
}

func TestCatalogWrites(t *testing.T) {
	f := newAgentProbeFixture(t)
	ctx, db := t.Context(), f.a.db
	exec(ctx, db, `CREATE TABLE catalog_writes(node text);
CREATE FUNCTION count_catalog_writes() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN INSERT INTO catalog_writes VALUES (new.id); RETURN new; END $$;
CREATE TRIGGER count_catalog AFTER UPDATE OF agent_probes ON agent_nodes FOR EACH ROW EXECUTE FUNCTION count_catalog_writes()`)
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Available: true, Version: "0.180.0"}, {Engine: "gemini", Found: true, Available: true}}
	ws := f.connect("desk", true, nil, nil, &probes)
	check := func(want int, stage string) {
		t.Helper()
		var count int
		must(db.QueryRowContext(ctx, `SELECT count(*) FROM catalog_writes WHERE node='desk'`).Scan(&count))
		t.Logf("%s: catalog updates=%d", stage, count)
		if count != want {
			t.Errorf("%s: want %d updates", stage, want)
		}
	}
	check(1, "registration")
	var last time.Time
	beat := func(rows []protocol.AgentProbeStatus) {
		t.Helper()
		payload := map[string]any{"type": "heartbeat", "active_worker_ids": []string{}, "catalog_revision": strings.Repeat("a", 64)}
		if rows != nil {
			payload["agent_probes"] = rows
		}
		must(ws.WriteJSON(payload))
		if readAgentProbeFrame(t, ws).Type != "heartbeat" {
			t.Fatal("missing heartbeat")
		}
		var at time.Time
		must(db.QueryRowContext(ctx, `SELECT last_seen FROM agent_nodes WHERE id='desk' AND online`).Scan(&at))
		if !at.After(last) {
			t.Fatal("liveness did not advance")
		}
		last = at
	}
	beat(nil)
	for range 5 {
		beat(probes)
	}
	beat([]protocol.AgentProbeStatus{probes[1], probes[0]})
	check(1, "steady")
	probes[0].Available = false
	beat(probes)
	if exists(ctx, db, `SELECT FROM node_agents WHERE node_id='desk' AND engine='codex' AND ready`) {
		t.Fatal("forged revision hid logout")
	}
	check(2, "logout")
	beat([]protocol.AgentProbeStatus{})
	beat([]protocol.AgentProbeStatus{})
	check(3, "empty")
	if exists(ctx, db, `SELECT FROM node_agents WHERE node_id='desk' AND ready`) || !exists(ctx, db, `SELECT FROM agent_nodes WHERE id='desk' AND agent_probes='[]'`) {
		t.Fatal("explicit empty snapshot ignored")
	}
	ws = f.connect("desk", true, nil, nil, &[]protocol.AgentProbeStatus{})
	beat(nil)
	check(4, "reconnected")
}
