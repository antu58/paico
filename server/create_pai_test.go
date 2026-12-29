package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func newEllaFixture(t *testing.T) *collaborationFixture {
	t.Helper()
	f := newCollaborationFixture(t)
	f.a.avatars = newAvatarStore()
	f.a.avatars.catalog = testAvatarCatalog(t)
	exec(f.ctx, f.a.db, "UPDATE bots SET kind='secretary',role_type='secretary',name='艾拉',avatar=$2 WHERE id=$1", f.bots[0], ellaAvatarID)
	tx(f.ctx, f.a.db, func(t *sql.Tx) { f.a.initBuiltin(f.ctx, t, f.p.UserID) })
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,status,queue_input)
		VALUES($1,$2,'user','请创建一位设计派派',$3,'sending','{"owner_workbench":true}')`, id(), f.origin, f.turn)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	return f
}

func createPaiArgs() map[string]any {
	return map[string]any{
		"name":    "小澄",
		"summary": "我是你的设计伙伴，关注产品体验和可用性，把复杂需求变成清晰、易用的界面。",
		"persona": "我负责设计方案和体验验证。\n我不替主人决定产品方向；我先了解目标，再用具体例子解释交互取舍。\n我会主动检查细节，表达清楚、自然。",
	}
}

func paiAction(args map[string]any) map[string]any {
	return map[string]any{"action": "pais.create", "input": args}
}

func (f *collaborationFixture) paiCommand(choice string) map[string]any {
	var task, activity string
	must(f.a.db.QueryRow("SELECT task_id,id FROM decisions WHERE session_id=$1 AND kind='pai-create' ORDER BY created_at DESC LIMIT 1", f.origin).Scan(&task, &activity))
	return map[string]any{"task_id": task, "activity_id": activity, "expected_revision": 1, "decision": choice}
}
func (f *collaborationFixture) decidePai(choice string, status int) map[string]any {
	api := foregroundTestAPI{f.t, f.a, f.p, f.bots[0], f.origin}
	return api.call(f.a.decidePai, "POST", f.origin, string(mustJSON(f.paiCommand(choice))), "", status)
}

func (f *collaborationFixture) proposePai(args map[string]any) protocol.ToolResultPayload {
	f.t.Helper()
	source := "建派 "
	for _, v := range args {
		source += v.(string) + "\n"
	}
	m, next := f.startOwnerTurn(source)
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "create_pai", OperationID: digest(id()), Args: mustJSON(args)})))
	var out protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
	return out
}

func (f *collaborationFixture) createPai(args map[string]any, code int) map[string]any {
	f.t.Helper()
	out := f.proposePai(args)
	if code == 400 {
		if out.OK || out.Code != "invalid_arguments" {
			f.t.Fatal("unsafe profile accepted or wrong code", out.Code)
		}
		return nil
	}
	if !out.OK || !strings.Contains(string(out.Result), "pending_confirmation") {
		f.t.Fatal("no proposal", out.Code)
	}
	return f.decidePai("confirm", code)
}

func TestPaisCreateHost(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, user := f.a, f.ctx, f.p.UserID
	a.avatars = newAvatarStore()
	a.avatars.catalog = testAvatarCatalog(t)
	const target = "12345678-1234-4321-8123-123456789abc"
	a.connectTestHostID(t, f.p, target)
	exec(ctx, a.db, `UPDATE agent_nodes SET name='Design Mac',alias='MacBookPro' WHERE user_id=$1 AND id=$2`, user, target)
	exec(ctx, a.db, `UPDATE agent_nodes SET name='Shared',alias=$2 WHERE user_id=$1 AND id='fixture-host'`, user, target)
	other := a.initUser(ctx, id())
	seedTestHost(ctx, a.db, other)
	exec(ctx, a.db, `UPDATE agent_nodes SET name='Private',alias='MacBookPro' WHERE user_id=$1`, other)
	profile := createPaiArgs()
	source := profile["name"].(string) + " " + profile["summary"].(string) + " " + profile["persona"].(string)
	m, next := f.startOwnerTurn(source)
	invoke := func(node string) string {
		args := createPaiArgs()
		if node != "" {
			args["host_node_id"] = node
		}
		item := digest(id())
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "create_pai", OperationID: item, Args: mustJSON(args)})))
		return item
	}
	result := func() (out protocol.ToolResultPayload) {
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		return out
	}
	exec(ctx, a.db, `UPDATE agent_nodes SET host_protocol=1,alias='Shared' WHERE user_id=$1 AND id='desk'`, user)
	exec(ctx, a.db, `UPDATE node_agents SET enabled=false WHERE user_id=$1 AND node_id=$2`, user, target)
	for node, want := range map[string]string{
		"Private": "HOST_NOT_FOUND", "Design": "HOST_NOT_FOUND", "desk": "PAI_HOST_OFFLINE",
		"worker": "HOST_UNSUPPORTED", target: "HOST_AGENT_UNAVAILABLE", "shared": "select_node",
	} {
		invoke(node)
		out := result()
		if out.OK || out.Code != want || len(out.Result) == 0 {
			t.Errorf("%s: got %q, want %q with details", node, out.Code, want)
		}
		if out.Code == "select_node" {
			var choice struct {
				Candidates []map[string]string
				Action     string `json:"suggested_action"`
			}
			must(json.Unmarshal(out.Result, &choice))
			if len(choice.Candidates) != 2 || choice.Candidates[0]["node_id"] != "desk" || choice.Candidates[1]["node_id"] != "fixture-host" || !strings.Contains(choice.Action, "host_node_id") {
				t.Fatal(choice)
			}
		}
	}
	f.fact("SELECT WHERE NOT EXISTS (SELECT FROM decisions WHERE session_id=$1)", f.origin)
	exec(ctx, a.db, `UPDATE node_agents SET enabled=true WHERE user_id=$1 AND node_id=$2`, user, target)
	for idx, tc := range []struct{ input, want string }{{"", "fixture-host"}, {target, target}, {"  dESIGN mac ", target}, {"MacBookPro", target}} {
		if idx > 0 {
			m, next = f.startOwnerTurn(source)
		}
		invoke(tc.input)
		if out := result(); !out.OK {
			t.Fatal(tc.input, out.Code)
		}
		f.fact("SELECT FROM decisions WHERE session_id=$1 AND turn_id=$2 AND kind='pai-create' AND target_id=$3 AND status='pending'", f.origin, m.TurnID, tc.want)
		if tc.input == "MacBookPro" {
			exec(ctx, a.db, `UPDATE agent_nodes SET alias='' WHERE user_id=$1 AND id=$2`, user, target)
			f.decidePai("confirm", 200)
		} else {
			f.decidePai("cancel", 200)
		}
	}
	f.fact("SELECT FROM bots WHERE user_id=$1 AND name='小澄' AND host_node_id=$2", user, target)
	f.fact("SELECT FROM decisions WHERE session_id=$1 HAVING count(*)=4", f.origin)
}

func TestCreatePaiApprovalBindsTurnAndProfile(t *testing.T) {
	f := newEllaFixture(t)
	args := createPaiArgs()
	f.tool(f.sender, "create_pai", args, 403)
	f.tool(f.sender, "use_action", paiAction(args), 403)
	out := f.proposePai(args)
	if !out.OK || out.Committed == nil {
		t.Fatal("no durable result", out.Code)
	}
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you AND active_turn_id IS NULL", f.origin)
	f.fact(`SELECT FROM decisions d JOIN task_cards c USING(user_id,id) WHERE d.session_id=$1 AND d.kind='pai-create' AND NOT c.need_callback AND d.payload_json->'card'->>'persona' IS NULL AND d.id=$2`, f.origin, out.Committed.MessageID)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' HAVING count(*)=1", f.origin)
	if f.decidePai("preview", 200)["persona"] != args["persona"] {
		t.Fatal("wrong final persona")
	}
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	cmd := f.paiCommand("confirm")
	for k, v := range map[string]any{"task_id": id(), "activity_id": id(), "expected_revision": 2, "persona": "changed", "host_node_id": "elsewhere", "owner": true} {
		bad := f.paiCommand("confirm")
		bad[k] = v
		status := 400
		if k == "expected_revision" || k == "activity_id" || k == "task_id" {
			status = 409
		}
		api.call(f.a.decidePai, "POST", f.origin, string(mustJSON(bad)), "", status)
	}
	api.p.Subject = id()
	api.call(f.a.decidePai, "POST", f.origin, string(mustJSON(cmd)), "", 403)
	exec(f.ctx, f.a.db, "UPDATE node_agents SET enabled=false WHERE user_id=$1 AND node_id='fixture-host'", f.p.UserID)
	f.decidePai("confirm", 409)
	f.fact("SELECT FROM decisions WHERE id=$1 AND status='pending'", cmd["activity_id"])
	exec(f.ctx, f.a.db, "UPDATE node_agents SET enabled=true WHERE user_id=$1 AND node_id='fixture-host'", f.p.UserID)
	results := make(chan int, 4)
	for _, choice := range []string{"confirm", "cancel", "confirm", "cancel"} {
		body := string(mustJSON(f.paiCommand(choice)))
		go func() {
			r := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			r.SetPathValue("id", f.origin)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.decidePai)).ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	var wins int
	for range cap(results) {
		switch code := <-results; code {
		case 200:
			wins++
		case 409:
		default:
			t.Fatal(code)
		}
	}
	if wins != 2 {
		t.Fatal("non-idempotent decision", wins)
	}
	f.fact(`SELECT FROM decisions d WHERE d.id=$1 AND revision=2 AND (SELECT count(*) FROM bots WHERE user_id=d.user_id AND name='小澄')=(d.status='accepted')::int AND NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=d.id)`, cmd["activity_id"])
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you AND active_turn_id IS NULL", f.origin)
}

func TestCreatePaiBoundary(t *testing.T) {
	for _, tc := range []struct {
		label, body, name string
		valid             bool
	}{
		{"single", "好", "好", false}, {"reply", "可以。", "可以", false}, {"repeated", "好的，好的！", "好的", false}, {"punctuation", "建一个！", "！", false},
		{"short", "建一个 QA", "QA", true}, {"role", "帮我建开发", "开发", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newEllaFixture(t)
			m, next := f.startOwnerTurn(tc.body)
			args := map[string]string{"name": tc.name, "summary": tc.name, "persona": tc.name}
			must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{OperationID: digest(id()), Tool: "create_pai", Args: mustJSON(args)})))
			var out protocol.ToolResultPayload
			must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
			if out.OK != tc.valid || (out.Committed != nil) != tc.valid {
				t.Fatal("proposal validity", out.Code)
			}
			if tc.valid {
				f.decidePai("cancel", 200)
				return
			}
			if out.Code != "invalid_arguments" || !bytes.Contains(out.Result, []byte("reason")) {
				t.Fatal("missing correction")
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1) AND NOT EXISTS(SELECT FROM task_cards WHERE target_session_id=$1)", f.origin)
			f.fact("SELECT FROM bots WHERE user_id=$1 HAVING count(*)=$2", f.p.UserID, len(f.bots))
		})
	}
	for label, value := range map[string]string{"billing": "sk_" + "live_" + strings.Repeat("z", 20), "access-id": "AK" + "IA" + strings.Repeat("Q", 16)} {
		t.Run(label, func(t *testing.T) {
			f := newEllaFixture(t)
			next := f.observeHost()
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			api.send("帮我建 QA "+value, "queue", nil, 202)
			m := next(protocol.TurnStart)
			if bytes.Contains(m.Payload, []byte(value)) {
				t.Error("credential in turn")
			}
			args := map[string]string{"name": "QA", "summary": "QA", "persona": value}
			must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{OperationID: digest(id()), Tool: "create_pai", Args: mustJSON(args)})))
			var out protocol.ToolResultPayload
			must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
			if out.OK || out.Code != "invalid_arguments" || bytes.Contains(out.Result, []byte(value)) {
				t.Fatal("unsafe Core handling", out.Code)
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1)", f.origin)
		})
	}
}

func TestCreatePaiTemplateAndInvalidation(t *testing.T) {
	f := newEllaFixture(t)
	const role = "Android 开发工程师"
	fields := map[string]any{"name": role, "summary": role, "persona": role}
	if out := f.proposePai(fields); !out.OK {
		t.Fatal(out.Code)
	}
	persona := f.decidePai("preview", 200)["persona"].(string)
	if !strings.Contains(persona, role) || persona == role {
		t.Fatal("missing trusted role template")
	}
	bot := f.decidePai("confirm", 200)["id"]
	if bot == nil || f.decidePai("confirm", 200)["id"] != bot {
		t.Fatal("unstable result")
	}
	f.decidePai("cancel", 409)
	f.fact("SELECT FROM bots WHERE id=$1 AND name=$2 AND persona=$3", bot, role, persona)
	f.fact("SELECT FROM decisions d WHERE d.session_id=$1 AND ("+publicQuestion+")->>'bot_id'=$2 AND d.revision=2", f.origin, bot)
	if out := f.proposePai(createPaiArgs()); !out.OK {
		t.Fatal(out.Code)
	}
	exec(f.ctx, f.a.db, "UPDATE agent_nodes SET host_configured_at=clock_timestamp() WHERE user_id=$1 AND id='fixture-host'", f.p.UserID)
	f.a.expirePaiProposals(f.ctx)
	f.decidePai("confirm", 409)
	f.fact("SELECT FROM decisions WHERE session_id=$1 AND status='expired' AND result_ref IS NULL", f.origin)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you AND active_turn_id IS NULL", f.origin)
	f.fact("SELECT FROM bots WHERE user_id=$1 HAVING count(*)=$2", f.p.UserID, len(f.bots)+1)
}

func TestCreatePaiUsesOrdinaryOwnerChat(t *testing.T) {
	for _, message := range []string{"请帮我新建一位派派，根据以下说明为 TA 建立清晰的自我认知和自我介绍：\n\n设计伙伴", "Please create a new Pai for me and write a clear self-identity and introduction based on this description:\n\nDesigner"} {
		f := newEllaFixture(t)
		rt := setupQueueRuntime(t, f.a)
		api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "")}
		mid := api.send(message, "queue", nil, 202)["message_id"].(string)
		req := rt.next(strings.Split(message, "\n")[0])
		if req.Message != message || req.start.Origin != originOwner || !slices.Contains(req.start.AllowedTools, "create_pai") {
			t.Fatal("not an ordinary owner turn")
		}
		api.waitReply(mid, "reply "+message)
		f.fact("SELECT FROM bots WHERE user_id=$1 HAVING count(*)=$2", f.p.UserID, len(f.bots))
	}
}

func TestEllaCreatePaiInOwnerTurn(t *testing.T) {
	f := newEllaFixture(t)
	a := f.a
	args := createPaiArgs()
	args["summary"] = strings.Repeat("我会用心打磨体验。", 12) + "我会让每个小细节更可靠。"
	if len([]rune(args["summary"].(string))) != 120 {
		t.Fatal("invalid test fixture")
	}
	// Capture a cursor before creation so the real delta path must project
	// the new Pai. The owner-scoped SSE uses the same committed outbox.
	read := func(path string, handler http.HandlerFunc) map[string]json.RawMessage {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		recoverHTTP(handler).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		var result map[string]json.RawMessage
		must(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	snapshot := read("/api/v1/workspace", a.workspaceSnapshot)
	var cursor string
	must(json.Unmarshal(snapshot["cursor"], &cursor))
	ctx, cancel := context.WithTimeout(f.ctx, 15*time.Second)
	defer cancel()
	bus := testLiveBus(t, "skiff:test-create-pai:")
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	for !hub.Ready() {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	service := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) {
		return f.p.UserID, f.p.Expires, true
	}}
	sse := httptest.NewServer(service.Handler())
	defer sse.Close()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, sse.URL+"/notifications/stream", nil)
	must(err)
	stream, err := sse.Client().Do(r)
	must(err)
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK {
		t.Fatal(stream.Status)
	}

	created := f.createPai(args, 200)
	if f.decidePai("confirm", 200)["id"] != created["id"] {
		t.Fatal("lost idempotent result")
	}
	f.decidePai("cancel", 409)
	key, ok := created["id"].(string)
	if !ok || !validID.MatchString(key) || len(created) != 3 || created["name"] != args["name"] || created["summary"] != args["summary"] {
		t.Fatal("unexpected Pai receipt", created)
	}
	asset := a.avatars.catalog[defaultBotAvatarID]
	asset.ID = defaultPhotos[ordinaryAvatarIDs[0]]
	if !validJellyAvatar(asset.ID, false) || !strings.HasPrefix(asset.ID, "jelly:1:F5B537:") {
		t.Fatal("missing default photo for pais.create")
	}
	f.fact("SELECT FROM bots WHERE id=$1 AND avatar=$2 AND avatar_file_id=$3 AND avatar_filename=$4", key, asset.ID, asset.FileID, asset.Filename)
	f.fact("SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND name=$3 AND summary=$4 AND persona=$5 AND role_type='design' AND kind='member'", f.p.UserID, key, args["name"], args["summary"], args["persona"])
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM bot_skills WHERE user_id=$1 AND bot_id=$2)", f.p.UserID, key)
	dir := filepath.Join(a.root, f.p.UserID, "bots", key)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("Core created a Pai directory")
	}
	f.fact("SELECT FROM bots WHERE id=$1 AND host_node_id='fixture-host'", key)
	f.fact("SELECT 1 FROM event_outbox WHERE user_id=$1 AND resource_type='bot' AND resource_id=$2 AND type='bot.created'", f.p.UserID, key)
	for {
		n, err := eventbus.DispatchBatch(ctx, a.db, bus)
		must(err)
		if n < 100 {
			break
		}
	}
	scan := bufio.NewScanner(stream.Body)
	seen := false
	for scan.Scan() {
		if scan.Text() != "event: bot.created" || !scan.Scan() {
			continue
		}
		var e eventbus.Event
		must(json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &e))
		if e.ResourceID == key {
			if e.UserID != f.p.UserID || e.ResourceType != "bot" {
				t.Fatal(e)
			}
			seen = true
			break
		}
	}
	if !seen {
		t.Fatal("missing bot.created SSE", scan.Err())
	}
	delta := read("/api/v1/workspace/delta?since="+url.QueryEscape(cursor), a.workspaceDelta)
	if !strings.Contains(string(delta["bots"]), asset.ID) || !strings.Contains(string(read("/api/v1/workspace", a.workspaceSnapshot)["bots"]), asset.ID) {
		t.Fatal("missing default photo in delta or fresh workspace")
	}
	if string(delta["resync_required"]) != "false" || !strings.Contains(string(delta["bots"]), key) || delta["tasks"] == nil || delta["projects"] != nil {
		t.Fatal("missing created Pai in delta", delta)
	}
}

func TestCreatePaiAuthorizationAndValidation(t *testing.T) {
	f := newEllaFixture(t)
	a := f.a
	original := a.calls[f.sender]
	for _, tc := range []struct {
		label string
		edit  func(*callContext)
	}{
		{"stateless", func(c *callContext) { c.Bot = f.bots[1]; c.Session = ""; c.Turn = ""; c.Permission = "full" }},
		{"external", func(c *callContext) { c.External = true }},
		{"IM", func(c *callContext) { c.IM = true }},
		{"trusted inbound", func(c *callContext) {
			c.IngressID = id()
			c.RootOrigin = originIM
			c.WorkspaceWriteMode = "ingress"
			c.TrustMode = fullTrust
		}},
		{"shared", func(c *callContext) { c.Permission = "read_only" }},
		{"webhook", func(c *callContext) { c.RootOrigin = originWebhook }},
		{"scheduled", func(c *callContext) {
			c.Scheduled = true
			c.RootOrigin = originSchedule
			c.WorkspaceWriteMode = "continuation"
		}},
		{"collaboration", func(c *callContext) { c.Collaboration = true; c.WorkspaceWriteMode = "continuation" }},
		{"memory upkeep", func(c *callContext) { c.Permission = "memory_upkeep" }},
		{"read only", func(c *callContext) { c.Permission = "read_only" }},
		{"lookup only", func(c *callContext) { c.Permission = "lookup_only" }},
		{"forwarded owner chain", func(c *callContext) { c.WorkspaceWriteMode = "none" }},
		{"missing provenance", func(c *callContext) { c.RootOrigin = "" }},
		{"missing mode", func(c *callContext) { c.WorkspaceWriteMode = "" }},
		{"stale turn", func(c *callContext) { c.Turn = id() }},
		{"nonowner", func(c *callContext) { c.Actor.Subject = id() }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			c := original
			tc.edit(&c)
			a.calls[f.sender] = c
			if tc.label != "stale turn" && tc.label != "nonowner" {
				payload := map[string]any{}
				c.issueTools(payload)
				if slices.Contains(payload["allowed_tools"].([]string), "create_pai") || slices.Contains(payload["allowed_tools"].([]string), "delete_pai") {
					t.Fatal("proposal discoverable")
				}
			}
			f.tool(f.sender, "use_action", paiAction(createPaiArgs()), 403)
			f.tool(f.sender, "use_action", paiAction(map[string]any{"name": "missing fields"}), 403)
			f.tool(f.sender, "use_action", map[string]any{"action": "pais.delete", "input": map[string]string{"bot_id": f.bots[1]}}, 403)
		})
	}
	a.calls[f.sender] = original
	// Even a nominally direct capability cannot promote a persisted
	// forwarded message into a creation request.
	exec(f.ctx, a.db, `UPDATE session_messages SET queue_input='{"source":{"kind":"forward","root_origin":"owner_workbench"}}' WHERE session_id=$1 AND turn_id=$2`, f.origin, f.turn)
	f.tool(f.sender, "use_action", paiAction(createPaiArgs()), 403)
	exec(f.ctx, a.db, `UPDATE session_messages SET queue_input='{"owner_workbench":true}' WHERE session_id=$1 AND turn_id=$2`, f.origin, f.turn)
	for _, tc := range []struct {
		field string
		value any
	}{
		{"name", ""}, {"name", strings.Repeat("字", 61)}, {"summary", ""}, {"summary", strings.Repeat("字", 121)}, {"persona", " "}, {"persona", nil},
		{"persona", 12}, {"role_type", "secretary"}, {"kind", "secretary"}, {"project_id", id()}, {"project_code", "P-001"},
	} {
		t.Run(tc.field+" invalid", func(t *testing.T) {
			args := createPaiArgs()
			args[tc.field] = tc.value
			f.tool(f.sender, "use_action", paiAction(args), 400)
		})
	}
	for _, avatar := range []string{ellaAvatarID, "mascot:unknown"} {
		args := createPaiArgs()
		args["avatar"] = avatar
		f.createPai(args, 400)
	}
	var count int
	must(a.db.QueryRow("SELECT count(*) FROM bots WHERE user_id=$1", f.p.UserID).Scan(&count))
	if count != len(f.bots) {
		t.Fatal("unauthorized creation changed bots", count)
	}
}

func TestOrdinaryPaiCreatesAfterApproval(t *testing.T) {
	f := newEllaFixture(t)
	a := f.a
	bot := f.bots[1]
	exec(f.ctx, a.db, "UPDATE bots SET role_type='developer' WHERE id=$1", bot)
	f.origin = a.createChatSession(f.ctx, a.db, f.p, bot, "Owner direct")
	exec(f.ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, f.turn)
	exec(f.ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,status,queue_input) VALUES($1,$2,'user','create',$3,'sending','{"owner_workbench":true}')`, id(), f.origin, f.turn)
	f.bots[0] = bot
	f.sender = f.cap(f.p, bot, f.origin, f.turn)
	c := a.calls[f.sender]
	payload := map[string]any{}
	c.issueTools(payload)
	if !slices.Contains(payload["allowed_tools"].([]string), "create_pai") {
		t.Fatal("ordinary Pai missing creation grant")
	}
	args := createPaiArgs()
	args["avatar"], args["role_type"] = "mascot:cat", "product"
	got := f.createPai(args, 200)
	f.fact("SELECT FROM bots WHERE id=$1 AND avatar='mascot:cat' AND role_type='product'", got["id"])
	f.fact("SELECT FROM bots WHERE id=$1 AND host_node_id='fixture-host'", got["id"])
}

func TestCreatePaiRejectsSensitiveProfile(t *testing.T) {
	f := newEllaFixture(t)
	f.a.protectSecretSource(f.ctx, f.a.calls[f.sender], "source-marker", "", secretTag{})
	for _, literal := range []string{f.sender, f.a.sourceSecret, "api_key=private-example", "sk-testcredential123456", "source-marker", "whsec_" + strings.Repeat("ab12", 8)} {
		w0 := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tx(f.ctx, f.a.db, func(q *sql.Tx) { f.a.checkPaiText(f.ctx, q, f.p.UserID, f.sender, literal) })
		})).ServeHTTP(w0, httptest.NewRequest("POST", "/", nil))
		if w0.Code != 400 {
			t.Fatal("unsafe Pai profile")
		}
		for _, field := range []string{"name", "summary"} {
			req := map[string]any{"operation": "tool", "target": "skiff", "action": "pais.create", "args_digest": digest(id()), "item_digest": digest(id()), "name": "Ada", "summary": "Design", "timeout_seconds": 1}
			req[field] = literal
			r := httptest.NewRequest("POST", "/internal/v1/approvals", bytes.NewReader(mustJSON(req)))
			r.Header.Set("Authorization", "Bearer "+f.sender)
			w := httptest.NewRecorder()
			f.a.toolTestHandler().ServeHTTP(w, r)
			if w.Code != 400 || strings.Contains(w.Body.String(), literal) {
				t.Fatal("sensitive approval preview")
			}
		}
		f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE strpos(payload_json::text,$1)>0)
			AND NOT EXISTS(SELECT FROM session_messages WHERE strpos(content,$1)>0)
			AND NOT EXISTS(SELECT FROM bot_sessions WHERE strpos(last_message_preview,$1)>0)`, literal)
	}
	f.fact("SELECT FROM bots WHERE user_id=$1 HAVING count(*)=$2", f.p.UserID, len(f.bots))
	souls, err := filepath.Glob(filepath.Join(f.a.root, f.p.UserID, "bots", "*", "SOUL.md"))
	must(err)
	if len(souls) != 0 {
		t.Fatal("rejected profile left a SOUL.md")
	}
	args := createPaiArgs()
	args["summary"] = "说明 whsec_ 前缀的用途"
	f.createPai(args, 200)
}

func TestMemberSummaryPreservesExplicitContent(t *testing.T) {
	summary := strings.Repeat("字", 119) + "。"
	if got := memberSummaryIn("", summary, "design", "我负责设计。"); got != summary {
		t.Fatal(got)
	}
	if got := memberSummaryIn("", "", "design", "我负责设计。"+strings.Repeat("字", 140)); got != "我负责设计。" {
		t.Fatal(got)
	}
	if got := memberSummaryIn("", "", "design", strings.Repeat("字", 140)); strings.HasPrefix(got, "字") || !strings.HasSuffix(got, "。") {
		t.Fatal(got)
	}
}
