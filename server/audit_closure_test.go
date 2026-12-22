package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The confirmation/session lifecycle is tested against a fresh migration in
// an isolated schema; the cloud executor is bounded and controllable.
func TestAuditCoreSessionClosure(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "audit_core_" + id()
	exec(ctx, admin, "CREATE SCHEMA "+schema)
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	defer db.Close()
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/user-cli/probe" {
			jsonOut(w, 200, workerGoogleFixture())
			return
		}
		jsonOut(w, 200, map[string]string{"text": "普通回复"})
	}))
	defer runtime.Close()
	avatars := newAvatarStore()
	avatars.catalog = testAvatarCatalog(t)
	a := &app{db: db, root: t.TempDir(), avatars: avatars, nodes: map[string]*nodeConn{}, calls: map[string]callContext{}, runtimeURL: runtime.URL, sourceSecret: strings.Repeat("r", 32), runtimeSecret: strings.Repeat("r", 32)}

	p := actor{Subject: "owner", UserID: a.initUser(ctx, "owner"), Expires: time.Now().Add(time.Hour)}
	connect, closeNode := reauditSocket(t, a, p, "claude")
	ws := connect("cloud")
	defer closeNode(ws, "cloud")
	invoke := func(fn http.HandlerFunc, method, key, body string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, contextKey{}, p))
		r.SetPathValue("id", key)
		r.SetPathValue("nodeId", key)
		w := httptest.NewRecorder()
		recoverHTTP(fn).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s expected %d got %d: %s", method, key, status, w.Code, w.Body.String())
		}
		v := map[string]any{}
		if status != 204 {
			must(json.Unmarshal(w.Body.Bytes(), &v))
		}
		return v
	}
	create := func(table, body string) map[string]any {
		return invoke(func(w http.ResponseWriter, r *http.Request) { a.create(w, r, table) }, "POST", "", body, 201)
	}
	remove := func(table, key string, status int) map[string]any {
		return invoke(func(w http.ResponseWriter, r *http.Request) { a.remove(w, r, table) }, "DELETE", key, "", status)
	}
	update := func(table, key, body string, status int) map[string]any {
		return invoke(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, table) }, "PATCH", key, body, status)
	}
	member := create("bots", `{"name":"开发助手"}`)["id"].(string)
	project := create("projects", `{"name":"共享项目","bot_ids":["`+member+`"]}`)["id"].(string)
	other := create("bots", `{"name":"无关成员"}`)["id"].(string)
	create("projects", `{"name":"无关项目","bot_ids":["`+other+`"]}`)
	// B02: unavailable/offline cards keep the online default-ready choices.
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents,online) VALUES($1,'offline',$2,'Offline','desktop',true,false),($1,'not-ready',$2,'Unavailable','desktop',true,true)", p.UserID, p.Subject)
	for _, node := range []string{"offline", "not-ready"} {
		route := a.resolveExecution(ctx, db, p, member, "", node)
		if route.Status != "node_offline" && route.Status != "agent_unavailable" || len(route.Options) != 1 || route.Options[0].ID != "cloud" {
			t.Fatal(route)
		}
	}
	// B01: do not start cloud execution until the original session/message
	// reference has already committed, and refuse to discard an active job.
	session := a.createChatSession(ctx, db, p, member, "任务闭环")
	invoke(a.plainChat, "POST", member, `{"session_id":"`+session+`","message":"执行任务","execute":true,"node_id":"choose-device"}`, 200)
	confirm := invoke(a.confirmExecution, "POST", session, decisionInput(db, session, `{"confirm":true,"node_id":"cloud","engine":"codex","model":"discarded"}`), 202)
	worker := confirm["worker_id"].(string)
	var frame protocol.Message
	must(ws.ReadJSON(&frame))
	if frame.Job == nil || frame.Job.ID != worker {
		t.Fatal(frame)
	}
	if !exists(ctx, db, "SELECT 1 FROM workers w JOIN session_messages m ON m.id=w.message_id JOIN bot_sessions s ON s.id=w.session_id WHERE w.id=$1 AND s.status='running' AND m.content='' AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.id=w.id AND c.to_kind='device') AND w.engine='agy'", worker) {
		t.Fatal("worker/session/message linkage missing")
	}
	if res := remove("bots", member, 409); res["code"] != "ACTIVE_WORKERS_EXIST" {
		t.Fatal(res)
	}
	invoke(a.deleteChatSession, "DELETE", session, "", 409)
	invoke(a.updateChatSession, "PATCH", session, `{"status":"idle"}`, 200)
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND status='running'", session) {
		t.Fatal("active worker reset")
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "succeeded", Log: "任务完成摘要"}))
	deadline := time.Now().Add(3 * time.Second)
	for !exists(ctx, db, "SELECT 1 FROM workers WHERE id=$1 AND status='succeeded'", worker) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !exists(ctx, db, `SELECT 1 FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.id=$1 AND s.status='idle' AND s.unread_count>0 AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.status='done') AND (SELECT result_summary FROM task_cards WHERE origin_message_id=m.id)='任务完成摘要'`, session) {
		t.Fatal("terminal summary/session did not converge")
	}
	messages := invoke(a.chatSessionMessages, "GET", session, "", 200)
	// Chat carries the reference, never the raw device output.
	transcript := string(mustJSON(messages))
	if strings.Contains(transcript, "任务完成摘要") || !strings.Contains(transcript, `"reply_to_card_id":"`+worker+`"`) {
		t.Fatal("device result must stay on the linked task card")
	}
	for _, typ := range []string{"worker.updated", "session.updated", "message.created"} {
		if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type=$2", p.UserID, typ) {
			t.Fatal("missing event", typ)
		}
	}
	// B04: an ordinary reply is not an item decision, and project deletion
	// closes the item card rather than leaving its decision session stuck.
	item := invoke(a.createOwnerTask, "POST", "", `{"project_id":"`+project+`","title":"需要选择"}`, 201)["id"].(string)
	patchTask := func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "") }
	invoke(patchTask, "PATCH", item, `{"status":"needs-you"}`, 200)
	var itemSession, itemBot string
	must(db.QueryRow("SELECT s.id,s.bot_id FROM bot_sessions s JOIN decisions m ON m.session_id=s.id WHERE m.kind='item-decision' AND m.task_id=$1", item).Scan(&itemSession, &itemBot))
	invoke(a.plainChat, "POST", itemBot, `{"session_id":"`+itemSession+`","message":"请解释原因"}`, 200)
	invoke(a.updateChatSession, "PATCH", itemSession, `{"needs_you":false}`, 200)
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you", itemSession) {
		t.Fatal("item pending state was cleared by ordinary message")
	}
	// B06: project-scoped worker is protected too.
	projectWorker := id()
	exec(ctx, db, "INSERT INTO workers(user_id,id,bot_id,project_id,node_id,engine,task) VALUES($1,$2,$3,$4,'cloud','claude','fixture')", p.UserID, projectWorker, member, project)
	remove("projects", project, 409)
	exec(ctx, db, "UPDATE workers SET status='failed' WHERE id=$1", projectWorker)
	// B05: use scoped lookup helpers and validate only bound data.
	if raw := string(a.lookupBoundProject(ctx, db, p, project, "", "")); strings.Contains(raw, "无关项目") || strings.Contains(raw, "无关成员") || !strings.Contains(raw, "共享项目") {
		t.Fatal(raw)
	}
	if raw := string(a.lookupBoundProjectBots(ctx, db, p, itemBot, project, "", "").Items); strings.Contains(raw, "无关成员") {
		t.Fatal(raw)
	}
	token := id() + id()
	a.callsMu.Lock()
	a.calls[token] = callContext{Actor: p, Bot: member, Permission: "read_only", Project: project, Until: p.Expires}
	a.callsMu.Unlock()
	for _, tool := range []string{"lookup_bots", "lookup_projects", "lookup_nodes", "list_agents"} {
		r := httptest.NewRequest("POST", "/internal/tools/"+tool, strings.NewReader(`{"scope":"global"}`))
		r.SetPathValue("tool", tool)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.internalTool)).ServeHTTP(w, r)
		want := 200
		if tool == "lookup_nodes" || tool == "list_agents" {
			want = 403
		}
		if w.Code != want || strings.Contains(w.Body.String(), "无关成员") || strings.Contains(w.Body.String(), "无关项目") || strings.Contains(w.Body.String(), "not-ready") {
			t.Fatalf("read-only scoped response invalid: %s", tool)
		}
	}
	// Project-only changes never write member files or consume file quota.
	first := filepath.Join(a.root, p.UserID, "bots", member, "MEMORY.md")
	second := filepath.Join(a.root, p.UserID, "bots", other, "MEMORY.md")
	firstBefore, err := os.ReadFile(first)
	must(err)
	secondBefore, err := os.ReadFile(second)
	must(err)
	current := a.cloudStorage(ctx, db, p.UserID)
	exec(ctx, db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", p.UserID, current.UsedBytes+32)
	update("projects", project, `{"description":"`+strings.Repeat("长", 1000)+`","link_bot_ids":["`+other+`"]}`, 200)
	firstAfter, err := os.ReadFile(first)
	must(err)
	secondAfter, err := os.ReadFile(second)
	must(err)
	if string(firstAfter) != string(firstBefore) || string(secondAfter) != string(secondBefore) || !exists(ctx, db, "SELECT 1 FROM project_bots WHERE project_id=$1 AND bot_id=$2", project, other) {
		t.Fatal("project edit touched memory or lost relation")
	}
	exec(ctx, db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", p.UserID, defaultCloudQuotaBytes)
	update("projects", project, `{"unlink_bot_ids":["`+other+`"]}`, 200)
	// A failed membership change must not affect projection or any file.
	func() {
		defer func() { _ = recover() }()
		defer a.quotaWriteLock(ctx, p.UserID)()
		tx(ctx, db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			a.updateProjectEntity(ctx, t, p, project, false, input{"description": jsonString("不能落库"), "link_bot_ids": []byte(`["` + other + `"]`)})
			panic("fixture transaction rollback")
		})
	}()
	firstAfter, err = os.ReadFile(first)
	must(err)
	secondAfter, err = os.ReadFile(second)
	must(err)
	if string(firstAfter) != string(firstBefore) || string(secondAfter) != string(secondBefore) || exists(ctx, db, "SELECT 1 FROM project_bots WHERE project_id=$1 AND bot_id=$2", project, other) {
		t.Fatal("rollback changed project memory or relation")
	}
	// B09: cancel execution, preserve other real pending facts.
	invoke(a.plainChat, "POST", itemBot, `{"session_id":"`+itemSession+`","message":"执行任务","execute":true,"node_id":"choose-device"}`, 200)
	invoke(a.confirmExecution, "POST", itemSession, decisionInput(db, itemSession, `{"confirm":false}`), 200)
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you AND NOT EXISTS(SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json->'proposal'<>'null'::jsonb)", itemSession) {
		t.Fatal("cancel erased real item or left route pending")
	}
	// The item actor may be the linked member, so use a known secretary.
	var secretary string
	must(db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", p.UserID).Scan(&secretary))
	groupSession := a.createChatSession(ctx, db, p, secretary, "项目组")
	invoke(a.plainChat, "POST", secretary, `{"session_id":"`+groupSession+`","message":"创建项目组"}`, 200)
	if !exists(ctx, db, "SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='普通回复' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(session_messages.session_id,session_messages.id))", groupSession) {
		t.Fatal("group keywords should reach the chat model")
	}
	if exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND (needs_you OR skiff_session_pending(id))", groupSession) {
		t.Fatal("group keywords intercepted the chat")
	}
	relationSession := a.createChatSession(ctx, db, p, member, "关系")
	turn := id()
	exec(ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", relationSession, turn)
	var code string
	must(db.QueryRow("SELECT code FROM projects WHERE id=$1", project).Scan(&code))
	proposal := a.seedProjectRelation(ctx, callContext{Actor: p, Bot: member, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: relationSession, Turn: turn}, input{"action": jsonString("unlink"), "code": jsonString(code)})
	a.finishPlainChat(p, relationSession, turn, "请确认", "", true)
	// Even after the worker exits, the unresolved item protects the project.
	remove("projects", project, 409)
	invoke(patchTask, "PATCH", item, `{"status":"done"}`, 200)
	remove("projects", project, 204)
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions s JOIN decisions m ON m.session_id=s.id WHERE s.id=$1 AND NOT s.needs_you AND m.kind='item-decision' AND m.task_id=$2 AND m.status='revoked' AND EXISTS(SELECT 1 FROM items WHERE id=$2 AND project_id IS NULL)", itemSession, item) {
		t.Fatal("deleted project left item pending")
	}
	invoke(a.answerProjectRelation, "POST", relationSession, decisionInput(db, relationSession, `{"proposal_id":"`+proposal.Relation.ProposalID+`","choice":"unlink"}`), 409)
	if exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND (needs_you OR skiff_session_pending(id))", relationSession) {
		t.Fatal("stale relation not expired")
	}
	// B16: one controlled preference per member, remove it when deleting
	// that node. Other notes must be left alone.
	a.rememberNode(ctx, p.UserID, member, "offline", "codex")
	a.rememberNode(ctx, p.UserID, member, "not-ready", "claude")
	pref, err := os.ReadFile(first)
	must(err)
	if strings.Count(string(pref), nodePreferencePrefix) != 1 || !strings.Contains(string(pref), "not-ready；Agent：claude") || strings.Contains(string(pref), "offline；Agent：codex") {
		t.Fatal(string(pref))
	}
	invoke(a.deleteNode, "DELETE", "not-ready", "", 204)
	pref, err = os.ReadFile(first)
	must(err)
	if strings.Contains(string(pref), nodePreferencePrefix) || exists(ctx, db, "SELECT 1 FROM bots WHERE id=$1 AND last_node_id IS NOT NULL", member) {
		t.Fatal("deleted node preference retained")
	}
	// Only marked platform lines are reserved.
	invoke(a.memory, "POST", member, `{"content":"日常设备使用记录"}`, 200)
	for _, prefix := range []string{"- 最近成功执行任务的工作节点：", devicePreferencePrefix, devicePreferenceEnglish} {
		invoke(a.memory, "POST", member, string(mustJSON(map[string]string{"content": prefix + "desktop-1；Agent：codex"})), 200)
	}
}
