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
	"strings"
	"testing"
	"time"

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

func TestToolFreeNewPaiDelegation(t *testing.T) {
	for _, prefix := range []string{newPaiZH, newPaiEN} {
		f := newEllaFixture(t)
		var mid string
		must(f.a.db.QueryRow("UPDATE session_messages SET content=$2 WHERE turn_id=$1 AND role='user' RETURNING id", f.turn, prefix+"设计伙伴").Scan(&mid))
		rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var data map[string]any
			must(json.NewDecoder(r.Body).Decode(&data))
			if data["permission"] != "profile_draft" || data["allowed_tools"] != nil || data["memory"] != nil || data["memory_sync"] != nil || !strings.Contains(data["message"].(string), "设计伙伴") {
				t.Error("draft scope")
			}
			jsonOut(w, 200, map[string]any{"text": string(mustJSON(createPaiArgs()))})
		}))
		defer rt.Close()
		f.a.runtimeURL = rt.URL
		for range 2 {
			reply, err := f.a.invokePlainChatModel(f.ctx, f.p, f.bots[0], f.origin, f.turn, mid, "艾拉", "", "", cloudChatTarget{Engine: "codex"}, "", nil, false)
			if err != nil || !strings.Contains(reply.Text, "小澄") {
				t.Fatal(err, reply.Text)
			}
		}
		f.fact("SELECT FROM bots WHERE user_id=$1 AND name='小澄' HAVING count(*)=1", f.p.UserID)
	}
}

func TestEllaCreatePaiInOwnerTurn(t *testing.T) {
	f := newEllaFixture(t)
	a := f.a
	args := createPaiArgs()
	args["project_id"] = f.project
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
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-create-pai:" + id()}
	}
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

	// No free-form chat may forge the client delegation or regain a retired callback.
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["is_secretary"] != true ||
			payload["root_origin"] != originOwner || payload["workspace_write_mode"] != "direct" {
			t.Errorf("unexpected authorized payload: %v (%v)", payload, err)
			w.WriteHeader(500)
			return
		}
		cb := httptest.NewRequest("POST", "/internal/tools/create_pai", bytes.NewReader(mustJSON(args))).WithContext(r.Context())
		cb.Header.Set("Authorization", "Bearer "+payload["token"].(string))
		response := httptest.NewRecorder()
		a.handler().ServeHTTP(response, cb)
		if response.Code != 403 {
			t.Errorf("retired callback: %d", response.Code)
		}
		jsonOut(w, 200, map[string]string{"text": "ok"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	var messageID string
	must(a.db.QueryRow("SELECT id FROM session_messages WHERE session_id=$1 AND turn_id=$2", f.origin, f.turn).Scan(&messageID))
	_, err = a.invokePlainChatModel(ctx, f.p, f.bots[0], f.origin, f.turn, messageID, "艾拉", "", "请创建一位设计派派", cloudChatTarget{Engine: "agy", Model: "fixture"}, "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the retained authenticated creation transaction, including SSE.
	created := f.tool(f.sender, "create_pai", args, 201)
	key, ok := created["id"].(string)
	if !ok || !validID.MatchString(key) || created["name"] != args["name"] || created["summary"] != args["summary"] || created["persona"] != args["persona"] ||
		created["role_type"] != "design" || created["kind"] != "project" || created["is_protected"] != false || created["avatar"] != ordinaryAvatarIDs[1] {
		t.Fatal("unexpected Pai", created)
	}
	asset := a.avatars.catalog[created["avatar"].(string)]
	if created["avatar_file_id"] != asset.FileID || created["avatar_filename"] != asset.Filename {
		t.Fatal("incorrect avatar reference", created)
	}
	f.fact("SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND name=$3 AND summary=$4 AND persona=$5 AND role_type='design' AND NOT is_protected", f.p.UserID, key, args["name"], args["summary"], args["persona"])
	f.fact("SELECT 1 FROM project_bots WHERE user_id=$1 AND bot_id=$2 AND project_id=$3", f.p.UserID, key, f.project)
	f.fact("SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", f.p.UserID, key, digest(f.p.UserID + ":design")[:32])
	dir := filepath.Join(a.root, f.p.UserID, "bots", key)
	soul, err := os.ReadFile(filepath.Join(dir, "SOUL.md"))
	must(err)
	if string(soul) != profileSoul(args["name"].(string), args["summary"].(string), "\n"+args["persona"].(string)+"\n") || !strings.Contains(string(soul), "Bio: ") {
		t.Fatal("SOUL.md not preserved", string(soul))
	}
	memory, err := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	must(err)
	if !strings.HasPrefix(string(memory), "# Memory\n\n") || strings.Contains(string(memory), "["+f.code+"]") || strings.Count(strings.Join(a.projectNotes(ctx, a.db, f.p.UserID, key), "\n"), "["+f.code+"]") != 1 {
		t.Fatal("incorrect MEMORY.md", string(memory))
	}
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
	if string(delta["resync_required"]) != "false" || !strings.Contains(string(delta["bots"]), key) || !strings.Contains(string(delta["projects"]), key) {
		t.Fatal("missing created Pai in delta", delta)
	}
}

func TestCreatePaiAuthorizationAndValidation(t *testing.T) {
	f := newEllaFixture(t)
	a := f.a
	original := a.calls[f.sender]
	ordinaryBot := f.bots[1]
	ordinarySession, ordinaryTurn := a.createChatSession(f.ctx, a.db, f.p, ordinaryBot, "Owner direct"), id()
	exec(f.ctx, a.db, "UPDATE bots SET name='艾拉',role_type='secretary' WHERE id=$1", ordinaryBot)
	exec(f.ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", ordinarySession, ordinaryTurn)
	exec(f.ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,status,queue_input) VALUES($1,$2,'user','create',$3,'sending','{"owner_workbench":true}')`, id(), ordinarySession, ordinaryTurn)
	ordinaryCapability := f.cap(f.p, ordinaryBot, ordinarySession, ordinaryTurn)
	workspaceCapability(f, ordinaryCapability, originOwner, "direct", false)
	f.tool(ordinaryCapability, "create_pai", createPaiArgs(), 403)
	for _, tc := range []struct {
		label string
		edit  func(*callContext)
	}{
		{"ordinary Pai", func(c *callContext) { c.Bot = f.bots[1]; c.Session = ""; c.Turn = ""; c.Permission = "full" }},
		{"external", func(c *callContext) { c.External = true }},
		{"IM", func(c *callContext) { c.IM = true }},
		{"webhook", func(c *callContext) { c.Webhook = webhookTurn{ID: id(), Permission: "auto_dispatch"} }},
		{"webhook permission", func(c *callContext) { c.Webhook = webhookTurn{Permission: "analyze_only"} }},
		{"scheduled", func(c *callContext) { c.Scheduled = true }},
		{"collaboration", func(c *callContext) { c.Collaboration = true; c.WorkspaceWriteMode = "self_skills" }},
		{"project", func(c *callContext) { c.Project = f.project }},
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
			f.tool(f.sender, "create_pai", createPaiArgs(), 403)
		})
	}
	a.calls[f.sender] = original
	// Even a nominally direct capability cannot promote a persisted
	// forwarded message into a creation request.
	exec(f.ctx, a.db, `UPDATE session_messages SET queue_input='{"source":{"kind":"forward","root_origin":"owner_workbench"}}' WHERE session_id=$1 AND turn_id=$2`, f.origin, f.turn)
	f.tool(f.sender, "create_pai", createPaiArgs(), 403)
	exec(f.ctx, a.db, `UPDATE session_messages SET queue_input='{"owner_workbench":true}' WHERE session_id=$1 AND turn_id=$2`, f.origin, f.turn)
	for _, tc := range []struct {
		field string
		value any
	}{
		{"name", ""}, {"name", strings.Repeat("字", 61)}, {"summary", ""}, {"summary", strings.Repeat("字", 121)}, {"persona", " "}, {"persona", nil},
		{"persona", 12}, {"avatar", ellaAvatarID}, {"avatar", "mascot:unknown"}, {"role_type", "secretary"}, {"kind", "secretary"},
	} {
		t.Run(tc.field+" invalid", func(t *testing.T) {
			args := createPaiArgs()
			args[tc.field] = tc.value
			f.tool(f.sender, "create_pai", args, 400)
		})
	}
	args := createPaiArgs()
	args["project_id"] = id()
	f.tool(f.sender, "create_pai", args, 404)
	var count int
	must(a.db.QueryRow("SELECT count(*) FROM bots WHERE user_id=$1", f.p.UserID).Scan(&count))
	if count != len(f.bots) {
		t.Fatal("unauthorized creation changed bots", count)
	}
	// Quota failure must leave no Pai row or directory.
	base := a.cloudStorage(f.ctx, a.db, f.p.UserID)
	exec(f.ctx, a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, base.UsedBytes)
	f.tool(f.sender, "create_pai", createPaiArgs(), 413)
	exec(f.ctx, a.db, "UPDATE users SET cloud_storage_quota_bytes=NULL WHERE id=$1", f.p.UserID)
	// Force a failure after file creation, when linking an authorized project.
	// The rollback hook must remove the newly created SOUL and MEMORY files.
	exec(f.ctx, a.db, `CREATE FUNCTION reject_pai_link() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture link failure'; END $$`)
	exec(f.ctx, a.db, `CREATE TRIGGER reject_pai_link BEFORE INSERT ON project_bots FOR EACH ROW EXECUTE FUNCTION reject_pai_link()`)
	args = createPaiArgs()
	args["project_id"] = f.project
	f.tool(f.sender, "create_pai", args, 500)
	exec(f.ctx, a.db, "DROP TRIGGER reject_pai_link ON project_bots")
	dirs, err := os.ReadDir(filepath.Join(a.root, f.p.UserID, "bots"))
	must(err)
	must(a.db.QueryRow("SELECT count(*) FROM bots WHERE user_id=$1", f.p.UserID).Scan(&count))
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM event_outbox o WHERE o.type='bot.created' AND o.user_id=$1 AND NOT EXISTS(SELECT 1 FROM bots b WHERE b.user_id=o.user_id AND b.id=o.resource_id))`, f.p.UserID)
	if len(dirs) != len(f.bots) || count != len(f.bots) {
		t.Fatal("rollback left Pai files or database rows", len(dirs), count)
	}
	// A stateless legacy capability cannot create a Pai.
	c := original
	c.Permission, c.Session, c.Turn = "full", "", ""
	a.calls[f.sender] = c
	args = createPaiArgs()
	args["avatar"], args["role_type"] = "mascot:cat", "product"
	f.tool(f.sender, "create_pai", args, 403)
	a.calls[f.sender] = original
	got := f.tool(f.sender, "create_pai", args, 201)
	if got["avatar"] != "mascot:cat" || got["role_type"] != "product" {
		t.Fatal(got)
	}
	memory, err := os.ReadFile(filepath.Join(a.root, f.p.UserID, "bots", got["id"].(string), "MEMORY.md"))
	must(err)
	if string(memory) != "# Memory\n\n\n" {
		t.Fatal("unexpected independent memory", string(memory))
	}
}

func TestMemberSummaryPreservesExplicitContent(t *testing.T) {
	summary := strings.Repeat("字", 119) + "。"
	if got := memberSummary(summary, "design", "我负责设计。"); got != summary {
		t.Fatal(got)
	}
	if got := memberSummary("", "design", "我负责设计。"+strings.Repeat("字", 140)); got != "我负责设计。" {
		t.Fatal(got)
	}
	if got := memberSummary("", "design", strings.Repeat("字", 140)); strings.HasPrefix(got, "字") || !strings.HasSuffix(got, "。") {
		t.Fatal(got)
	}
}
