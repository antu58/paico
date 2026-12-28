package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func signedHost(key string, p actor, node, gen string, exp int64) string {
	enc := base64.RawURLEncoding.EncodeToString
	body := enc(mustJSON(map[string]any{"subject": p.Subject, "user_id": p.UserID, "node_id": node, "device_type": "cloud", "jti": id(), "iat": time.Now().Unix(), "exp": exp, "connection_id": gen}))
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("paico/managed-host/v1." + body))
	return body + "." + enc(mac.Sum(nil))
}

func managedRegister(user, node string) protocol.Message {
	return protocol.Message{Type: "register", UserID: user, NodeID: node, Name: node, HostProtocol: 1,
		Capabilities: &protocol.DeviceCapabilities{DeviceType: "cloud", SupportsAgents: true, SupportsFileTransfer: true, MCPCapabilities: json.RawMessage("[]")}, Engines: []string{"managed"}}
}

func TestHostProtocolAdmission(t *testing.T) {
	f := newAgentProbeFixture(t)
	p, key := f.p, id()
	t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", key)
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	for _, kind := range []string{"desktop", "server", "cloud", "ios", "android"} {
		t.Run(kind, func(t *testing.T) {
			node := "test-" + kind
			host := kind != "ios" && kind != "android"
			frame := map[string]any{"type": "register", "user_id": p.UserID, "node_id": node, "name": node,
				"capabilities": protocol.DeviceCapabilities{DeviceType: kind, SupportsAgents: host, SupportsFileTransfer: true, MCPCapabilities: json.RawMessage("[]")}}
			dial := func() *websocket.Conn {
				t.Helper()
				h := f.headers(p.Subject, "nodeSocket")
				exp := time.Now().Add(time.Minute)
				h.Set("X-User-Token-Expires-At", exp.Format(time.RFC3339))
				path := "/ws/node"
				if kind == "cloud" {
					path = "/internal/v1/managed-host"
					h = http.Header{}
					frame["engines"] = []string{"managed"}
					h.Set(managedHeader, signedHost(key, p, node, "", exp.Unix()))
				}
				ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, h)
				must(err)
				t.Cleanup(func() { ws.Close() })
				must(ws.SetReadDeadline(time.Now().Add(2 * time.Second)))
				must(ws.WriteJSON(frame))
				return ws
			}
			if host {
				snapshot := func() string {
					return string(many(t.Context(), f.a.db, "SELECT xmin,* FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node))
				}
				for _, existing := range []bool{false, true} {
					if existing {
						exec(t.Context(), f.a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,$2,$3,'original',$4)", p.UserID, node, p.Subject, kind)
					}
					before := snapshot()
					delete(frame, "host_protocol")
					for _, version := range []any{nil, 0, -1} {
						if version != nil {
							frame["host_protocol"] = version
						}
						err := dial().ReadJSON(&protocol.Message{})
						var closeErr *websocket.CloseError
						if snapshot() != before || !errors.As(err, &closeErr) || closeErr.Code != websocket.ClosePolicyViolation || closeErr.Text != "HOST_PROTOCOL_UPGRADE_REQUIRED" {
							t.Fatalf("host_protocol=%v existing=%v: expected upgrade rejection without writes, got %v", version, existing, err)
						}
					}
				}
				if kind == "cloud" {
					return // TestHostManagedAdmission covers signed renewal and heartbeat.
				}
				frame["host_protocol"] = 1
			}
			ws := dial()
			r := readAgentProbeFrame(t, ws)
			if r.Type != "registered" || host && (r.HostProtocol != 1 || readAgentProbeFrame(t, ws).Type != protocol.HostSync) {
				t.Fatal("registration failed")
			}
			must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
			if readAgentProbeFrame(t, ws).Type != "heartbeat" {
				t.Fatal("heartbeat failed")
			}
			assertProbeHTTP(t, f.call(p.Subject, "POST", "/nodes/"+node+"/renew-connection", "renewNodeConnection", `{"connection_id":"`+r.ConnectionID+`"}`), 204, "")
			if !exists(t.Context(), f.a.db, `SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online AND connection_id=$3
				AND connection_expires_at>now()+interval '30 minutes' AND supports_file_transfer AND supports_agents=$4 AND (host_protocol=1)=$4`, p.UserID, node, r.ConnectionID, host) {
				t.Fatal("renewal or capabilities mismatch")
			}
		})
	}
}

func TestHostDesktopReregistration(t *testing.T) {
	f := newAgentProbeFixture(t)
	p, ctx, db := f.p, t.Context(), f.a.db
	post := func(node, kind string) *httptest.ResponseRecorder {
		return f.call(p.Subject, "POST", "/nodes/register-device", "registerDevice", `{"node_id":"`+node+`","device_type":"`+kind+`","name":"new","os_version":"new"}`)
	}
	assertProbeHTTP(t, post("desk", "desktop"), 200, "")
	ws := f.connect("desk", true, nil, nil, nil)
	exec(ctx, db, `INSERT INTO bots(user_id,id,host_node_id,host_epoch,name,avatar_file_id,avatar_filename) VALUES($1,$2,'desk',7,'Bot','file','seed.png')`, p.UserID, id())
	for _, online := range []bool{true, false} {
		if !online {
			must(ws.Close())
			reauditWait(t, f.a, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND NOT online", p.UserID)
		}
		snapshot := func() string {
			return string(one(ctx, db, `SELECT n.xmin,n.*,b.host_epoch FROM agent_nodes n JOIN bots b ON (b.user_id,b.host_node_id)=(n.user_id,n.id)
				WHERE n.user_id=$1 AND n.id='desk' AND n.host_protocol=1 AND b.host_epoch=7`, p.UserID))
		}
		before := snapshot()
		for range 2 {
			w := post("desk", "desktop")
			assertProbeHTTP(t, w, 200, "")
			row := platformObject(t, w)
			if row["online"] != online || row["name"] != "desk" || row["supports_agents"] != true {
				t.Fatal("expected the existing desktop")
			}
		}
		for _, kind := range []string{"ios", "android", "server"} {
			assertProbeHTTP(t, post("desk", kind), 409, "HOST_CHANGED")
		}
		assertProbeHTTP(t, f.call(p.Subject, "POST", "/nodes/register-device", "registerDevice", `{"node_id":"desk","device_type":"desktop","name":"new","host_protocol":0}`), 409, "HOST_CHANGED")
		if snapshot() != before {
			t.Fatal("REST rewrote a Host v1 registration")
		}
	}
	for _, kind := range []string{"server", "cloud"} {
		exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,host_protocol) VALUES($1,$2,$3,'original',$4,1)`, p.UserID, "host-"+kind, p.Subject, kind)
		assertProbeHTTP(t, post("host-"+kind, "desktop"), 409, "HOST_CHANGED")
	}
	assertProbeHTTP(t, post("host-server", "server"), 409, "HOST_CHANGED")
	assertProbeHTTP(t, post("phone", "ios"), 200, "")
	assertProbeHTTP(t, post("phone", "desktop"), 409, "HOST_CHANGED")
	assertProbeHTTP(t, f.call("other", "POST", "/nodes/register-device", "registerDevice", `{"user_id":"`+p.UserID+`","node_id":"desk","device_type":"desktop","name":"other"}`), 403, "")
	exec(ctx, db, "UPDATE agent_nodes SET owner_subject='other' WHERE user_id=$1 AND id='desk'", p.UserID)
	assertProbeHTTP(t, post("desk", "desktop"), 403, "")
}

func TestHostManagedAdmission(t *testing.T) {
	f := newAgentProbeFixture(t)
	p := f.p
	key := id()
	const node = "pool-1"
	exp := time.Now().Add(time.Minute).Unix()
	token := signedHost(key, p, node, "", exp)
	register := managedRegister(p.UserID, node)
	register.Tools = []protocol.DeviceTool{{ID: "github", Installed: true, Name: "private-diagnostic"}}
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	dial := func(token string, status int) *websocket.Conn {
		t.Helper()
		path := "/ws/node"
		h := f.headers(p.Subject, "nodeSocket")
		if token != "" {
			path = "/internal/v1/managed-host"
			h = http.Header{managedHeader: {token}}
		}
		ws, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, h)
		if resp == nil || resp.StatusCode != status || (err == nil) != (status == 101) {
			t.Fatalf("want %d, got %v", status, err)
		}
		resp.Body.Close()
		return ws
	}
	reject := func(token string, m protocol.Message) {
		t.Helper()
		ws := dial(token, 101)
		defer ws.Close()
		must(ws.WriteJSON(m))
		must(ws.SetReadDeadline(time.Now().Add(2 * time.Second)))
		if err := ws.ReadJSON(&protocol.Message{}); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
			t.Fatalf("expected policy close: %v", err)
		}
	}
	t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", "")
	dial(token, 403)
	reject("", register)
	physical := managedRegister(p.UserID, node)
	physical.Capabilities.DeviceType = "desktop"
	reject("", physical)
	t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", key)
	reject("", register)
	dial(signedHost(id(), p, node, "", exp), 403)
	dial(token+"x", 403)
	deleted := actor{Subject: id(), UserID: id()}
	exec(t.Context(), f.a.db, "INSERT INTO users(id,subject,deleted_at) VALUES($1,$2,now())", deleted.UserID, deleted.Subject)
	dial(signedHost(key, deleted, node, "", exp), 403)
	for _, path := range []string{"/api/me", "/api/v1/workspace", "/ws/node"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set(managedHeader, token)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		assertProbeHTTP(t, w, 401, "")
	}
	dial(signedHost(key, p, node, "", exp+900), 403)
	dial(signedHost(key, p, node, "", time.Now().Unix()), 403)
	dial(signedHost(key, actor{UserID: id(), Subject: p.Subject}, node, "", exp), 403)
	dial(signedHost(key, actor{UserID: p.UserID, Subject: "other"}, node, "", exp), 403)
	reject(signedHost(key, p, "other", "", exp), register)
	reject(signedHost(key, p, node, "", exp), physical)
	foreign := register
	foreign.UserID = id()
	reject(signedHost(key, p, node, "", exp), foreign)
	for _, engines := range [][]string{nil, {"claude"}, {"managed", "managed"}} {
		m := register
		m.Engines = engines
		reject(signedHost(key, p, node, "", exp), m)
	}
	if exists(t.Context(), f.a.db, "SELECT FROM agent_nodes WHERE user_id=$1", p.UserID) {
		t.Fatal("unauthorized registration")
	}
	assertProbeHTTP(t, f.call(p.Subject, "GET", "/nodes/"+node+"/tools", "listDeviceTools", ""), 404, "")
	ws := dial(token, 101)
	defer ws.Close()
	dial(token, 403)
	register.Engines = []string{}
	must(ws.WriteJSON(register))
	r := readAgentProbeFrame(t, ws)
	if r.Type != "registered" || r.HostProtocol != 1 {
		t.Fatal("register")
	}
	syncFrame := readAgentProbeFrame(t, ws)
	must(ws.WriteJSON(hostEnvelope(protocol.HostState, syncFrame, protocol.HostStatePayload{RuntimeReady: true, Bots: []protocol.HostBotState{}})))
	renew := func(grant string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/internal/v1/managed-host", nil)
		if grant != "" {
			req.Header.Set(managedHeader, grant)
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		assertProbeHTTP(t, w, status, "")
	}
	assertProbeHTTP(t, f.call(p.Subject, "POST", "/nodes/"+node+"/renew-connection", "renewNodeConnection", `{"connection_id":"`+r.ConnectionID+`"}`), 403, "")
	renew("", 403)
	renew(signedHost(key, p, node, "", exp+30), 403)
	grant := signedHost(key, p, node, r.ConnectionID, exp+30)
	renew(grant, 204)
	if !exists(t.Context(), f.a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND connection_expires_at=$4", p.UserID, node, r.ConnectionID, time.Unix(exp+30, 0)) {
		t.Fatal("managed renewal not persisted")
	}
	renew(grant, 403)
	check := func(engines []string, ready bool) {
		t.Helper()
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat", Engines: engines}))
		if readAgentProbeFrame(t, ws).Type != "heartbeat" {
			t.Fatal("heartbeat")
		}
		row := platformObject(t, f.call(p.Subject, "GET", "/nodes/"+node, "getNode", ""))
		agents := row["agents"].([]any)
		if row["host_ready"] != ready || row["host_attached"] != true || row["all_agents_disabled"] != false || row["default_chat_engine"] != map[bool]any{true: "managed"}[ready] || len(agents) != 1 || len(row["agent_probes"].([]any)) != 0 {
			t.Fatal(row)
		}
		a := agents[0].(map[string]any)
		if a["engine"] != "managed" || a["enabled"] != true || a["name"] != "平台智能体" || a["auth_status"] != "not_required" || a["ready"] != ready || a["model"] != "" || a["thinking"] != "" {
			t.Fatal(a)
		}
		caps := row["capabilities"].(map[string]any)
		if len(caps) != 8 {
			t.Fatal(caps)
		}
		for k, v := range caps {
			if v != (k == "chat" || k == "worker" || k == "memory_read") {
				t.Fatal(caps)
			}
		}
	}
	check(nil, false)
	check([]string{"managed"}, true)
	check(nil, true)
	check([]string{}, false)
	check([]string{"managed"}, true)
	t.Run("DeviceTools", func(t *testing.T) { checkDeviceTools(t, f, ws, node, register.Tools[0]) })
	var agent string
	must(f.a.db.QueryRow("SELECT id FROM node_agents WHERE node_id=$1", node).Scan(&agent))
	for _, tc := range []struct{ method, path, op, body string }{
		{"GET", "/cli/codex", "getNodeCLI", ""}, {"POST", "/cli/codex", "manageNodeCLI", `{"action":"install"}`},
		{"PUT", "/models", "registerNodeModel", "{}"}, {"POST", "/probe-agents", "probeNodeAgents", "{}"}, {"POST", "/agents", "createNodeAgent", `{"engine":"codex"}`},
		{"PATCH", "/agents/" + agent, "updateNodeAgent", `{"enabled":false}`}, {"DELETE", "/agents/" + agent, "deleteNodeAgent", ""},
		{"PATCH", "", "updateNode", `{"default_worker_engine":""}`},
	} {
		assertProbeHTTP(t, f.call(p.Subject, tc.method, "/nodes/"+node+tc.path, tc.op, tc.body), 409, "HOST_MANAGED")
	}
	transfer := func(status int) {
		assertProbeHTTP(t, f.call(p.Subject, "POST", "/transfers", "createTransfer", `{"target_node_id":"pool-1","file_name":"note.txt","file_size":0,"sha256":"`+digest("")+`"}`), status, "")
	}
	transfer(201)
	ws.Close()
	queueEventually(t, func() bool {
		return exists(t.Context(), f.a.db, `SELECT FROM agent_nodes WHERE id=$1 AND NOT online`, node)
	})
	transfer(409)
	reconnected := dial(signedHost(key, p, node, "", exp), 101)
	defer reconnected.Close()
	register.Capabilities.SupportsFileTransfer = false
	must(reconnected.WriteJSON(register))
	if readAgentProbeFrame(t, reconnected).Type != "registered" || !exists(t.Context(), f.a.db, "SELECT FROM node_agents WHERE node_id=$1 AND id=$2 AND NOT ready", node, agent) {
		t.Fatal("reconnect must re-establish readiness and preserve the agent ID")
	}
	assertProbeHTTP(t, f.call(p.Subject, "DELETE", "/nodes/"+node, "deleteNode", ""), 204, "")
}

func TestHostManagedExtensions(t *testing.T) {
	f := newAgentProbeFixture(t)
	read := func(subject string) map[string]any {
		v := platformObject(t, f.call(subject, "GET", "/workspace", "workspaceSnapshot", ""))
		return v["onboarding"].(map[string]any)["extensions"].(map[string]any)
	}
	keys := []string{"host_acquisition", "node_detail", "account_extensions", "operations_panels", "node.list.banner"}
	for _, enabled := range append([]string{""}, keys...) {
		raw := ""
		if enabled != "" {
			raw = string(mustJSON(map[string]map[string]bool{f.p.UserID: {enabled: true}}))
		}
		t.Setenv("PAICO_ONBOARDING_EXTENSIONS", raw)
		f.a.extensions = configuredExtensions()
		for _, subject := range []string{f.p.Subject, "another"} {
			got := read(subject)
			if len(got) != len(keys) {
				t.Fatal(got)
			}
			for _, k := range keys {
				if got[k] != (subject == f.p.Subject && k == enabled) {
					t.Fatal(k, got)
				}
			}
		}
	}
}

func TestHostManagedLoop(t *testing.T)           { managedLoop(t, false) }
func TestHostManagedModelSelection(t *testing.T) { managedLoop(t, true) }

func managedLoop(t *testing.T, independent bool) {
	f := newAgentProbeFixture(t)
	ctx, p, a := t.Context(), f.p, f.a
	// Scheduled memory upkeep is not a foreground model-selection turn.
	exec(ctx, a.db, "UPDATE users SET memory_upkeep_enabled=false WHERE id=$1", p.UserID)
	key := id()
	t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", key)
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	jobs := make(chan protocol.Job, 2)
	var workerState atomic.Int32
	root := t.TempDir()
	const persona = "友好回应\n先说结论"
	recommended := id()
	exec(ctx, a.db, "INSERT INTO recommended_skills(id,slug,name,content,content_hash) VALUES($1,'test-managed','Test','Test',$2)", recommended, digest("Test"))
	skill := a.createSkill(ctx, p, id(), input{"name": mustJSON("fixture"), "scope": mustJSON("worker"), "content": mustJSON("reference")})
	connect := func(node, target, engine string) func() {
		h := f.headers(p.Subject, "nodeSocket")
		m := managedRegister(p.UserID, node)
		if engine == "managed" {
			m.ManagedModels, m.ResolveModels = independent, independent
			h = http.Header{}
			h.Set(managedHeader, signedHost(key, p, node, "", time.Now().Add(time.Minute).Unix()))
		} else {
			m.Capabilities.DeviceType = "desktop"
			m.NativeExecution = true
			m.Engines = []string{engine}
			m.NodeVersion = currentTestNode
			probe := protocol.AgentProbeStatus{Engine: engine, Found: true, Available: true, Runnable: true, Managed: true, SupportsChat: true, Status: "ready", Version: "2.1.1", Models: []protocol.AgentModelCapability{{ID: "sonnet", IsDefault: true}}}
			probe.PopulateModels()
			m.AgentProbes = &[]protocol.AgentProbeStatus{probe}
		}
		path := "/ws/node"
		if engine == "managed" {
			path = "/internal/v1/managed-host"
		}
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, h)
		must(err)
		c := host.NewConnection(ws, p.UserID, node)
		must(c.Send(m))
		r := readAgentProbeFrame(t, ws)
		child, cancel := context.WithCancel(ctx)
		rt := host.Runtime{Ready: func(e protocol.TurnEngine) bool { return e.Engine == "" || e.Engine == engine }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
			if d.Origin == "pai_setup" {
				if strings.Contains(string(d.Input), recommended) || len(d.AllowedTools) != 0 {
					t.Error("setup exposed recommendations or tools")
				}
				return string(mustJSON(map[string]any{"soul": "profile", "description_zh": "翻译", "description_en": "Translate", "skill_ids": []string{recommended}, "recommended_ids": []string{recommended}})), nil
			}
			if independent && engine == "managed" {
				var req struct{ Message string }
				must(json.Unmarshal(d.Input, &req))
				want := "medium"
				if req.Message == "platform route" {
					want = "high"
				}
				if d.PlatformDefault != (want == "high") || d.SelectionRevision != digest("channel-chat") || d.Provider != "pool-a" || d.Model != "same" || d.Thinking != want || d.Speed != "fast" {
					t.Error("actual managed model does not match the selected route")
				}
			}
			if d.Engine != engine {
				return "", errors.New("wrong turn engine")
			}
			var in struct{ Message string }
			must(json.Unmarshal(d.Input, &in))
			if in.Message == "update profile" {
				out, err := tool(protocol.ToolCallPayload{Tool: "update_self_profile", OperationID: digest(d.MessageID), Args: mustJSON(map[string]string{"persona": persona, "summary": "简明答疑"})})
				if err != nil || !out.OK {
					t.Errorf("%s: update profile: %s %v", engine, out.Code, err)
				}
				return "updated", nil
			}
			if in.Message != "dispatch 中文周报" {
				return "done", nil
			}
			if !independent && (d.Soul != persona+"\n" || strings.Contains(string(d.Profile), "友好回应") || !strings.Contains(string(d.Profile), "简明答疑")) {
				t.Errorf("%s: stale next-turn profile", engine)
			}
			v, err := tool(protocol.ToolCallPayload{Tool: "dispatch_worker", OperationID: digest(d.MessageID), Args: mustJSON(map[string]any{"node_id": target, "task": "check files", "need_callback": false})})
			if err != nil || !v.OK {
				return "", errors.New("dispatch denied")
			}
			if d.MemoryMode == "read_write" {
				if out, e := tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: json.RawMessage(`{"fact":"中文周报"}`)}); e != nil || !out.OK {
					return "", errors.New("memory denied")
				}
			}
			return "completed", nil
		}}
		k, err := host.NewKernel(child, root, srv.URL, p.UserID, node, r.ConnectionID, rt, c.Send)
		must(err)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer k.Close()
			_ = c.Run(child, host.Loop{Load: idleHostLoad, Handle: func(m protocol.Message) bool {
				if m.Type == protocol.WorkerSkill {
					if m.Error != "" || string(m.Data) != "reference" {
						t.Error("missing skill body")
					}
					for _, tc := range []struct {
						node, generation, file string
						version                int
					}{
						{"desk", r.ConnectionID, "", 1}, {node, id(), "", 1}, {node, r.ConnectionID, "../file", 1}, {node, r.ConnectionID, "", 2},
					} {
						req := protocol.Message{WorkerID: m.WorkerID, SkillID: skill, Version: tc.version, Path: tc.file}
						if denied := a.managedSkill(ctx, p, tc.node, tc.generation, req); denied.Error == "" || len(denied.Data) != 0 {
							t.Error("worker skill escaped grant")
						}
					}
					return c.Send(protocol.Message{Type: protocol.WorkerResult, WorkerID: m.WorkerID, Status: "succeeded", Log: "checked"}) == nil
				}
				if m.Type != protocol.ResolveModel {
					return k.Handle(m)
				}
				var query protocol.ModelQuery
				must(json.Unmarshal(m.Payload, &query))
				m.Type = protocol.ModelResolved
				source, level, revision := "bot", "medium", digest("channel-chat")
				if query.Kind == "worker" {
					source, level, revision = "platform", "high", digest("channel-one")
					if query.Model != nil {
						if *query.Model == (protocol.ModelSelection{Thinking: "medium"}) {
							level, revision = "medium", digest("channel-level")
						} else if *query.Model != (protocol.ModelSelection{Thinking: "xhigh"}) {
							t.Error("execution source supplied by caller")
						}
					}
					switch workerState.Load() {
					case 1:
						source, revision = "device", digest("channel-two")
					case 2:
						m.Payload = mustJSON(map[string]any{})
						return c.Send(m) == nil
					}
				} else if query.Model == nil {
					source, level = "platform", "high"
				}
				m.Payload = mustJSON(map[string]any{"source": source, "provider": "pool-a", "provider_label": "Pool", "model_label": "Same", "model": "same", "thinking": level, "speed": "priority", "context_window": 16384, "selection_revision": revision})
				return c.Send(m) == nil
			}, Dispatch: func(j protocol.Job) {
				jobs <- j
				if j.Engine == protocol.ManagedEngine && len(j.Skills) == 1 {
					_ = c.Send(protocol.Message{Type: protocol.WorkerRunning, WorkerID: j.ID})
					_ = c.Send(protocol.Message{Type: protocol.WorkerSkill, WorkerID: j.ID, RequestID: id(), SkillID: j.Skills[0].ID, Version: 1})
					return
				}
				_ = c.Send(protocol.Message{Type: protocol.WorkerResult, WorkerID: j.ID, Status: "succeeded", Log: "checked"})
			}})
		}()
		stop := sync.OnceFunc(func() {
			cancel()
			c.Close()
			<-done
			queueEventually(t, func() bool {
				return !exists(context.Background(), a.db, "SELECT FROM agent_nodes WHERE id=$1 AND online", node)
			})
		})
		t.Cleanup(stop)
		queueEventually(t, func() bool { h := a.hosts(ctx, a.db, p)[node]; return h != nil && h.project().Ready })
		return stop
	}
	stop := connect("pool", "desk", "managed")
	connect("desk", "pool", "claude")
	call := func(method, path, op, body string, status int) map[string]any {
		t.Helper()
		w := f.call(p.Subject, method, path, op, body)
		assertProbeHTTP(t, w, status, "")
		return platformObject(t, w)
	}
	first := call("POST", "/bots/first", "createFirstPai", `{"name":"禾","host_node_id":"pool"}`, 201)
	bot, session := first["bot"].(map[string]any)["id"].(string), first["session_id"].(string)
	add := func(node string) string {
		return call("POST", "/bots", "create_bots", `{"name":"派`+node+`","purpose":"翻译","idempotency_key":"`+id()+`","host_node_id":"`+node+`"}`, 201)["id"].(string)
	}
	managed := add("pool")
	queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, managed)["online"] == true })
	if exists(ctx, a.db, "SELECT FROM skills WHERE user_id=$1 AND recommended_skill_id=$2 UNION ALL SELECT FROM bot_skills WHERE bot_id=$3", p.UserID, recommended, managed) {
		t.Fatal("managed setup installed or mounted a recommendation")
	}
	desk := add("desk")
	a.setBotSkill(ctx, p, desk, skill, true)
	run := func(bot, session, target, engine string) {
		t.Helper()
		queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["online"] == true })
		if !independent {
			before := call("GET", "/workspace", "workspaceSnapshot", "", 200)["cursor"].(string)
			api := foregroundTestAPI{t, a, p, bot, session}
			api.waitReply(api.send("update profile", "queue", nil, 202)["message_id"].(string), "updated")
			files, _ := filepath.Glob(filepath.Join(root, "hosts", "*", bot, "SOUL.md"))
			if len(files) != 1 {
				t.Fatal("missing SOUL.md")
			}
			if b, err := os.ReadFile(files[0]); err != nil || string(b) != persona+"\n" {
				t.Fatal("stale SOUL.md")
			}
			delta := call("GET", "/workspace/delta?domains=bots&since="+before, "workspaceDelta", "", 200)
			var updated bool
			for _, raw := range delta["bots"].([]any) {
				b := raw.(map[string]any)
				if b["id"] == bot {
					updated = b["summary"] == "简明答疑" && b["persona"] == persona
				}
			}
			if !updated {
				t.Fatal("stale workspace profile")
			}
		}
		call("POST", "/bots/"+bot+"/chat", "plainChat", `{"session_id":"`+session+`","message":"dispatch 中文周报","client_message_id":"`+id()+`"}`, 202)
		select {
		case j := <-jobs:
			if independent && engine == protocol.ManagedEngine && (j.Provider != "pool-a" || j.Model != "same" || j.Thinking != "high" || j.Speed != "fast" || j.SelectionRevision != digest("channel-two")) {
				t.Error("job lost the authorized managed selection")
			}
			if engine == protocol.ManagedEngine && (len(j.Skills) != 1 || j.Skills[0].ID != skill) {
				t.Fatal("missing frozen worker skill")
			}
			if j.NodeID != target || j.Engine != engine || j.BotID != bot || j.TaskID == "" {
				t.Fatal("wrong worker route")
			}
			queueEventually(t, func() bool {
				return exists(ctx, a.db, `SELECT FROM workers w JOIN items i ON i.id=w.task_id AND i.user_id=w.user_id WHERE w.id=$1 AND w.session_id=$2 AND w.status='succeeded' AND EXISTS(SELECT FROM session_messages WHERE session_id=$2 AND role='assistant' AND content='completed')`, j.ID, session)
			})
		case <-time.After(5 * time.Second):
			t.Fatal("no dispatch to " + target)
		}
	}
	if independent {
		exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex',worker_selection_required=true,
 default_worker_model='{"engine":"codex","provider":"old","model":"retired"}' WHERE user_id=$1 AND id='pool'`, p.UserID)
		node := call("GET", "/nodes/pool", "getNode", "", 200)
		if node["default_worker_model"] != nil || node["worker_selection_required"] != nil {
			t.Error("managed host exposed obsolete local execution defaults")
		}
		current := a.routeExecution(ctx, a.db, p, bot, "pool")
		if current.Status != "ready" || current.InheritedFrom != "platform" || current.Provider != "pool-a" || current.Model != "same" || current.Thinking != "high" || current.Speed != "fast" {
			t.Error("worker preview did not resolve the actual model")
		}
		if r := a.routeWorker(ctx, a.db, p, bot, "pool", protocol.ModelSelection{Model: "same"}, nil); r.Status != "override_unsupported" {
			t.Fatal("accepted a caller-selected cloud source")
		}
		for _, tc := range []struct{ query, status, level string }{
			{"&thinking=medium", "ready", "medium"},
			{"&thinking=xhigh", "override_unsupported", ""}, // Host ignored the requested level.
			{"", "ready", "high"},
			{"&model=same&thinking=medium", "override_unsupported", ""},
			{"&provider=pool-a&thinking=medium", "override_unsupported", ""},
		} {
			choice := call("GET", "/bots/"+bot+"/execution-route?node_id=pool"+tc.query, "resolveExecutionRoute", "", 200)
			if choice["status"] != tc.status || tc.level != "" && (choice["thinking"] != tc.level || choice["model"] != "same" || choice["provider"] != "pool-a" || choice["speed"] != "fast") {
				t.Errorf("one-shot level %q resolved to %v, %v", tc.query, choice["status"], choice["thinking"])
			}
		}
		// A user-facing name and model can stay identical when the underlying source changes.
		tx(ctx, a.db, func(t *sql.Tx) {
			task := a.insertTask(ctx, t, p.UserID, bot, session, "doing", input{"title": mustJSON("approval")})
			insertDecision(ctx, t, p.UserID, session, "", task, id(), "", map[string]any{"kind": "execution-route"}, executionState{Task: "approved work", Route: current}, current)
		})
		workerState.Store(1)
		result := call("POST", "/sessions/"+session+"/execution", "confirmExecution", decisionInput(a.db, session, `{"confirm":true,"node_id":"pool"}`), 409)
		if result["code"] != "ROUTE_CHANGED" || exists(ctx, a.db, "SELECT FROM workers WHERE session_id=$1 UNION ALL SELECT FROM decisions WHERE session_id=$1 AND status='pending'", session) {
			t.Fatal("old card authorized another source")
		}
		workerState.Store(2)
		if a.routeExecution(ctx, a.db, p, bot, "pool").Status == "ready" {
			t.Fatal("disabled source is still ready")
		}
		call("POST", "/bots/"+bot+"/workers", "dispatchWorker", `{"task":"disabled","node_id":"pool"}`, 409)
		if exists(ctx, a.db, "SELECT FROM workers WHERE bot_id=$1", bot) {
			t.Fatal("disabled source accepted work")
		}
		workerState.Store(1)
		if exists(ctx, a.db, "SELECT FROM node_agents WHERE user_id=$1 AND node_id='pool'", p.UserID) {
			t.Fatal("managed directory created a CLI")
		}
		f.patchSelection("pool", bot, `{"chat_model":{"engine":"codex","model":"same","provider":"pool-a"}}`, 400)
		f.patchSelection("pool", bot, `{"chat_model":{"provider":"pool-a","model":"same","thinking":"medium","speed":"warp"}}`, 400)
		f.patchSelection("pool", bot, `{"chat_model":{"provider":"pool-a","model":"same","thinking":"medium"}}`, 409)
		f.patchSelection("pool", bot, `{"chat_model":{"provider":"pool-a","model":"same","thinking":"medium","speed":"priority"}}`, 200)
		if !exists(ctx, a.db, "SELECT FROM bots WHERE id=$1 AND chat_speed='fast'", bot) {
			t.Fatal("managed override not canonical")
		}
		f.patchSelection("pool", bot, `{"chat_model":{"provider":"pool-a","model":"same","thinking":"medium","speed":"fast"}}`, 200)
		exec(ctx, a.db, "UPDATE bots SET chat_speed='priority' WHERE id=$1", bot)
		for range 8 {
			exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'user',$3,clock_timestamp(),'{"owner_workbench":true}')`, id(), session, strings.Repeat("字", 1000))
		}
		row := call("GET", "/nodes/pool", "getNode", "", 200)
		b := a.hostBot(ctx, a.db, p, bot)
		if row["managed_models"] != true || b["chat_model"] == nil || b["chat_speed"] != "fast" || b["chat"] != nil || b["effective_chat"] != nil {
			t.Fatal("managed selection must not populate legacy CLI fields")
		}
	}
	run(bot, session, "desk", "claude")
	if independent && !exists(ctx, a.db, `SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction'`, session) {
		t.Fatal("managed window ignored")
	}
	if independent {
		f.patchSelection("pool", bot, `{"chat_model":null}`, 200)
		api := foregroundTestAPI{t, a, p, bot, session}
		var previous int64
		must(a.db.QueryRowContext(ctx, "SELECT engine_generation FROM bot_sessions WHERE id=$1", session).Scan(&previous))
		for range 2 {
			api.waitReply(api.send("platform route", "queue", nil, 202)["message_id"].(string), "done")
			if !exists(ctx, a.db, `SELECT FROM bot_sessions WHERE id=$1 AND chat_provider='pool-a' AND chat_model='same' AND chat_thinking='high' AND chat_speed='fast' AND engine_generation=$2`, session, previous+1) {
				t.Fatal("lost actual platform model or changed generation without changing model")
			}
		}
	}
	run(desk, call("POST", "/bots/"+desk+"/sessions", "createChatSession", "{}", 201)["id"].(string), "pool", "managed")
	path := "/bots/" + bot
	queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["memory_updated_at"] != nil })
	page, err := os.ReadFile(filepath.Join(root, "hosts", digest(srv.URL+"\x00"+p.UserID+"\x00pool"), bot, "MEMORY.md"))
	if err != nil || !strings.Contains(string(page), "中文周报") {
		t.Fatal("managed memory was not committed on its own host", err)
	}
	assertProbeHTTP(t, f.call(p.Subject, "PATCH", path, "update_bots", `{"chat":{"engine":"claude"}}`), 409, "HOST_MANAGED")
	stop()
	assertProbeHTTP(t, f.call(p.Subject, "PATCH", path, "update_bots", `{"chat":null}`), 409, "HOST_MANAGED")
	hostRead(t, a)(p, "bots/"+bot+"/memory", http.StatusNotFound)
	assertProbeHTTP(t, f.call(p.Subject, "POST", path+"/chat", "plainChat", `{"session_id":"`+session+`","message":"offline","client_message_id":"off"}`), 409, "PAI_HOST_OFFLINE")
}

func TestManagedCatalogEvents(t *testing.T) {
	f := newAgentProbeFixture(t)
	p, ctx, db := f.p, t.Context(), f.a.db
	key := id()
	t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", key)
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	const node = "pool"
	grant := signedHost(key, p, node, "", time.Now().Add(time.Minute).Unix())
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/internal/v1/managed-host", http.Header{managedHeader: {grant}})
	must(err)
	defer ws.Close()
	reg := managedRegister(p.UserID, node)
	reg.ManagedModels, reg.ResolveModels, reg.CatalogRevision = true, true, digest("initial")
	must(ws.WriteJSON(reg))
	if readAgentProbeFrame(t, ws).Type != "registered" {
		t.Fatal("registration")
	}
	sync := readAgentProbeFrame(t, ws)
	must(ws.WriteJSON(hostEnvelope(protocol.HostState, sync, protocol.HostStatePayload{RuntimeReady: true})))
	beat := func(revision string) int {
		t.Helper()
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat", Engines: reg.Engines, CatalogRevision: revision}))
		if readAgentProbeFrame(t, ws).Type != "heartbeat" {
			t.Fatal("missing heartbeat")
		}
		var count int
		must(db.QueryRowContext(ctx, `SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id=$2`, p.UserID, node).Scan(&count))
		return count
	}
	initial := beat(reg.CatalogRevision)
	exec(ctx, db, `CREATE FUNCTION reject_probe_write() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN RAISE EXCEPTION 'managed settings are not agent probes'; END $$;
        CREATE TRIGGER guard_probes AFTER UPDATE OF agent_probes ON agent_nodes FOR EACH ROW EXECUTE FUNCTION reject_probe_write()`)
	if beat(reg.CatalogRevision) != initial || beat("") != initial {
		t.Fatal("steady heartbeat notified again")
	}
	updated := digest("disabled by owner")
	if beat(updated) != initial+1 || beat(updated) != initial+1 {
		t.Fatal("remote devices missed or duplicated the change")
	}
	if beat(digest("default changed")) != initial+2 {
		t.Fatal("second change was suppressed")
	}
}
