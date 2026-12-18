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

// Use the real blocking approval endpoint and answer the original decision.
func (f *collaborationFixture) paiReview(args map[string]any, choice, operation string) func(map[string]any, int) map[string]any {
	t := f.t
	t.Helper()
	item := digest(id())
	req := map[string]any{"operation": "tool", "target": "skiff", "action": "pais.create", "args_digest": digest(string(mustJSON(paiAction(args)))), "item_digest": item, "name": args["name"], "summary": args["summary"], "timeout_seconds": 5}
	if choice == "expired" || choice == "late" {
		req["timeout_seconds"] = 1
		if choice == "late" {
			choice = "allow"
		}
	}
	if choice == "mismatch" {
		req["name"], choice = "其他派派", "allow"
	}
	post := func(path string, payload any, approval string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, bytes.NewReader(mustJSON(payload)))
		r.Header.Set("Authorization", "Bearer "+f.sender)
		if approval != "" {
			r.Header.Set("X-Skiff-Approval", approval)
			r.Header.Set("X-Skiff-Item", item)
			r.Header.Set("X-Skiff-Tool-Operation", operation)
		}
		w := httptest.NewRecorder()
		f.a.handler().ServeHTTP(w, r)
		return w
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post("/internal/v1/approvals", req, "") }()
	reauditWait(t, f.a, "SELECT FROM session_messages WHERE session_id=$1 AND queue_input->>'approval_item'=$2", f.origin, item)
	var approval, task, activity string
	must(f.a.db.QueryRow(`SELECT d.target_id,d.task_id,d.id FROM decisions d JOIN session_messages m USING(session_id,id)
		WHERE session_id=$1 AND queue_input->>'approval_item'=$2 AND d.kind='agent-approval' AND d.status='pending'
		AND d.payload_json#>>'{card,title}'='创建派派 · '||$3 AND d.payload_json#>>'{card,description}'=$4
		AND d.payload_json#>>'{card,action_label_en}'='Create Pai · '||$3||' — '||$4
		AND NOT d.payload_json::text LIKE '%persona%'`, f.origin, item, req["name"], req["summary"]).Scan(&approval, &task, &activity))
	if choice != "expired" {
		f.answerReview(approval, task, activity, choice)
	}
	want := map[string]string{"allow": "allowed", "deny": "denied", "expired": "expired"}[choice]
	if w := <-done; w.Code != 200 || !strings.Contains(w.Body.String(), want) {
		t.Fatal(w.Code, w.Body)
	}
	return func(input map[string]any, code int) map[string]any {
		t.Helper()
		w := post("/internal/tools/use_action", paiAction(input), approval)
		if w.Code != code {
			t.Fatal(w.Code, w.Body)
		}
		var result map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
}

func (f *collaborationFixture) createPai(args map[string]any, code int) map[string]any {
	f.t.Helper()
	return f.paiReview(args, "allow", digest(id()))(args, code)
}

func TestCreatePaiApprovalBindsTurnAndProfile(t *testing.T) {
	f := newEllaFixture(t)
	args := createPaiArgs()
	f.tool(f.sender, "create_pai", args, 403)
	f.tool(f.sender, "use_action", paiAction(args), 403)
	for _, choice := range []string{"deny", "expired", "mismatch"} {
		f.paiReview(args, choice, digest(id()))(args, 403)
	}
	op := digest(id())
	use := f.paiReview(args, "allow", op)
	changed := createPaiArgs()
	changed["persona"] = "changed"
	use(changed, 403)
	call := f.a.calls[f.sender]
	call.Turn = id()
	f.a.calls[f.sender] = call
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", f.origin, call.Turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,status,queue_input) VALUES($1,$2,'user','again',$3,'sending','{"owner_workbench":true}')`, id(), f.origin, call.Turn)
	use(args, 403)
	f.fact("SELECT FROM bots WHERE user_id=$1 HAVING count(*)=$2", f.p.UserID, len(f.bots))
	use = f.paiReview(args, "late", op)
	time.Sleep(time.Second)
	use(args, 403)
	use = f.paiReview(args, "allow", op)
	first := use(args, 201)
	use(args, 403)
	if f.paiReview(args, "allow", op)(args, 201)["id"] != first["id"] {
		t.Fatal("receipt changed")
	}
	f.fact("SELECT FROM bots WHERE user_id=$1 AND name='小澄' HAVING count(*)=1", f.p.UserID)
}

func TestCreatePaiUsesOrdinaryOwnerChat(t *testing.T) {
	for _, message := range []string{"请帮我新建一位派派，根据以下说明为 TA 建立清晰的自我认知和自我介绍：\n\n设计伙伴", "Please create a new Pai for me and write a clear self-identity and introduction based on this description:\n\nDesigner"} {
		f := newEllaFixture(t)
		var mid string
		must(f.a.db.QueryRow("UPDATE session_messages SET content=$2 WHERE turn_id=$1 AND role='user' RETURNING id", f.turn, message).Scan(&mid))
		rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var data struct {
				Permission, Message string
				Tools               []string `json:"allowed_tools"`
			}
			must(json.NewDecoder(r.Body).Decode(&data))
			if data.Permission != "plain_chat" || !slices.Contains(data.Tools, "create_pai") || !strings.Contains(data.Message, message) {
				t.Error("not an ordinary owner turn")
			}
			jsonOut(w, 200, map[string]any{"text": string(mustJSON(createPaiArgs()))})
		}))
		defer rt.Close()
		f.a.runtimeURL = rt.URL
		_, err := f.a.invokePlainChatModel(f.ctx, f.p, f.bots[0], f.origin, f.turn, mid, "艾拉", "", message, cloudChatTarget{Engine: "codex"}, "", nil, false)
		must(err)
		f.fact("SELECT FROM bots WHERE user_id=$1 HAVING count(*)=$2", f.p.UserID, len(f.bots))
	}
}

func TestEllaCreatePaiInOwnerTurn(t *testing.T) {
	f := newEllaFixture(t)
	a := f.a
	args := createPaiArgs()
	args["project_code"] = f.code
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

	created := f.createPai(args, 201)
	key, ok := created["id"].(string)
	if !ok || !validID.MatchString(key) || len(created) != 3 || created["name"] != args["name"] || created["summary"] != args["summary"] {
		t.Fatal("unexpected Pai receipt", created)
	}
	asset := a.avatars.catalog[ordinaryAvatarIDs[0]]
	f.fact("SELECT FROM bots WHERE id=$1 AND avatar=$2 AND avatar_file_id=$3 AND avatar_filename=$4", key, asset.ID, asset.FileID, asset.Filename)
	f.fact("SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND name=$3 AND summary=$4 AND persona=$5 AND role_type='design' AND kind='project'", f.p.UserID, key, args["name"], args["summary"], args["persona"])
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
		{"shared", func(c *callContext) { c.Project = f.project; c.Permission = "read_only" }},
		{"webhook", func(c *callContext) { c.RootOrigin = originWebhook }},
		{"scheduled", func(c *callContext) {
			c.Scheduled = true
			c.RootOrigin = originSchedule
			c.WorkspaceWriteMode = "continuation"
		}},
		{"collaboration", func(c *callContext) { c.Collaboration = true; c.WorkspaceWriteMode = "continuation" }},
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
			if tc.label != "stale turn" && tc.label != "nonowner" {
				payload := map[string]any{}
				c.issueTools(payload)
				if slices.Contains(payload["allowed_tools"].([]string), "create_pai") {
					t.Fatal("creation discoverable")
				}
			}
			f.tool(f.sender, "use_action", paiAction(createPaiArgs()), 403)
			f.tool(f.sender, "use_action", paiAction(map[string]any{"name": "missing fields"}), 403)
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
		{"persona", 12}, {"role_type", "secretary"}, {"kind", "secretary"},
	} {
		t.Run(tc.field+" invalid", func(t *testing.T) {
			args := createPaiArgs()
			args[tc.field] = tc.value
			f.tool(f.sender, "use_action", paiAction(args), 400)
		})
	}
	args := createPaiArgs()
	args["project_id"] = id()
	f.createPai(args, 404)
	args["project_code"] = f.code
	f.createPai(args, 400)
	for _, avatar := range []string{ellaAvatarID, "mascot:unknown"} {
		args = createPaiArgs()
		args["avatar"] = avatar
		f.createPai(args, 400)
	}
	var count int
	must(a.db.QueryRow("SELECT count(*) FROM bots WHERE user_id=$1", f.p.UserID).Scan(&count))
	if count != len(f.bots) {
		t.Fatal("unauthorized creation changed bots", count)
	}
	// Quota failure must leave no Pai row or directory.
	base := a.cloudStorage(f.ctx, a.db, f.p.UserID)
	exec(f.ctx, a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, base.UsedBytes)
	f.createPai(createPaiArgs(), 413)
	exec(f.ctx, a.db, "UPDATE users SET cloud_storage_quota_bytes=NULL WHERE id=$1", f.p.UserID)
	// Force a failure after file creation, when linking an authorized project.
	// The rollback hook must remove the newly created SOUL and MEMORY files.
	exec(f.ctx, a.db, `CREATE FUNCTION reject_pai_link() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture link failure'; END $$`)
	exec(f.ctx, a.db, `CREATE TRIGGER reject_pai_link BEFORE INSERT ON project_bots FOR EACH ROW EXECUTE FUNCTION reject_pai_link()`)
	args = createPaiArgs()
	args["project_id"] = f.project
	f.createPai(args, 500)
	exec(f.ctx, a.db, "DROP TRIGGER reject_pai_link ON project_bots")
	dirs, err := os.ReadDir(filepath.Join(a.root, f.p.UserID, "bots"))
	must(err)
	must(a.db.QueryRow("SELECT count(*) FROM bots WHERE user_id=$1", f.p.UserID).Scan(&count))
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM event_outbox o WHERE o.type='bot.created' AND o.user_id=$1 AND NOT EXISTS(SELECT 1 FROM bots b WHERE b.user_id=o.user_id AND b.id=o.resource_id))`, f.p.UserID)
	if len(dirs) != len(f.bots) || count != len(f.bots) {
		t.Fatal("rollback left Pai files or database rows", len(dirs), count)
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
	f.sender = f.cap(f.p, bot, f.origin, f.turn)
	c := a.calls[f.sender]
	payload := map[string]any{}
	c.issueTools(payload)
	if !slices.Contains(payload["allowed_tools"].([]string), "create_pai") {
		t.Fatal("ordinary Pai missing creation grant")
	}
	args := createPaiArgs()
	args["avatar"], args["role_type"] = "mascot:cat", "product"
	got := f.createPai(args, 201)
	f.fact("SELECT FROM bots WHERE id=$1 AND avatar='mascot:cat' AND role_type='product'", got["id"])
	memory, err := os.ReadFile(filepath.Join(a.root, f.p.UserID, "bots", got["id"].(string), "MEMORY.md"))
	must(err)
	if string(memory) != "# Memory\n\n\n" {
		t.Fatal("unexpected independent memory", string(memory))
	}
}

func TestCreatePaiRejectsSensitiveProfile(t *testing.T) {
	f := newEllaFixture(t)
	f.a.protectSecretSource(f.ctx, f.a.calls[f.sender], "source-marker", "", secretTag{})
	for _, literal := range []string{f.sender, f.a.runtimeSecret, "api_key=private-example", "sk-testcredential123456", "source-marker", "whsec_" + strings.Repeat("ab12", 8)} {
		args := createPaiArgs()
		args["persona"] = literal
		f.createPai(args, 400)
		for _, field := range []string{"name", "summary"} {
			req := map[string]any{"operation": "tool", "target": "skiff", "action": "pais.create", "args_digest": digest(id()), "item_digest": digest(id()), "name": "Ada", "summary": "Design", "timeout_seconds": 1}
			req[field] = literal
			r := httptest.NewRequest("POST", "/internal/v1/approvals", bytes.NewReader(mustJSON(req)))
			r.Header.Set("Authorization", "Bearer "+f.sender)
			w := httptest.NewRecorder()
			f.a.handler().ServeHTTP(w, r)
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
	if len(souls) != len(f.bots) {
		t.Fatal("rejected profile left a SOUL.md")
	}
	args := createPaiArgs()
	args["summary"] = "说明 whsec_ 前缀的用途"
	f.createPai(args, 201)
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
