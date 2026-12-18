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
)

// Historical proposals still have to settle through the original HTTP contract.
func (a *app) seedProjectRelation(ctx context.Context, call callContext, args input) questionCard {
	var p projectRelationProposal
	must(json.Unmarshal(mustJSON(args), &p))
	p.ProposalID = id()
	var result questionCard
	tx(ctx, a.db, func(t *sql.Tx) {
		if p.Code != "" {
			_, p.ExistingName, _ = resolveProjectCode(ctx, t, call.Actor.UserID, p.Code)
			if p.Name == "" {
				p.Name = p.ExistingName
			}
		}
		result = p.card()
		var card map[string]any
		must(json.Unmarshal(mustJSON(result), &card))
		result.TaskID = a.decisionTask(ctx, t, call, result.Title, card)
		result.ActivityID = id()
		insertDecision(ctx, t, call.Actor.UserID, call.Session, call.Turn, result.TaskID, result.ActivityID, result.Title, card, p, nil)
	})
	return result
}

func TestFlexibleProjectsAndLookup(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "flexible_projects_" + id()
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
	avatars := newAvatarStore()
	avatars.catalog = testAvatarCatalog(t)
	a := &app{db: db, root: t.TempDir(), nodes: map[string]*nodeConn{}, calls: map[string]callContext{}, avatars: avatars}

	p := actor{UserID: a.initUser(ctx, "owner"), Subject: "owner", Expires: time.Now().Add(time.Hour)}
	other := a.initUser(ctx, "other")
	request := func(fn http.HandlerFunc, method, body, pathID, nodeID string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, contextKey{}, p))
		r.SetPathValue("id", pathID)
		r.SetPathValue("nodeId", nodeID)
		w := httptest.NewRecorder()
		recoverHTTP(fn).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s expected %d, got %d: %s", method, status, w.Code, w.Body.String())
		}
		var v map[string]any
		if status != 204 {
			must(json.Unmarshal(w.Body.Bytes(), &v))
		}
		return v
	}
	projectHandler := func(w http.ResponseWriter, r *http.Request) { a.create(w, r, "projects") }
	memberHandler := func(w http.ResponseWriter, r *http.Request) { a.create(w, r, "bots") }
	projectUpdate := func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "projects") }
	projectDelete := func(w http.ResponseWriter, r *http.Request) { a.remove(w, r, "projects") }
	pr := request(projectHandler, "POST", `{"name":"客户归档","node_ids":["unused"],"bot_templates":["development"]}`, "", "", 201)
	project := pr["id"].(string)
	if pr["code"] != "P-001" || len(pr["bot_ids"].([]any)) != 0 || len(pr["node_ids"].([]any)) != 0 {
		t.Fatal(pr)
	}
	member := request(memberHandler, "POST", `{"description":"帮我开发客户归档系统"}`, "", "", 201)
	bot := member["id"].(string)
	if member["project_id"] != nil || member["group_id"] != nil || member["is_protected"] != false || member["summary"] == "" {
		t.Fatal(member)
	}
	path := a.root + "/" + p.UserID + "/bots/" + bot + "/MEMORY.md"
	mem := func() string {
		b, err := os.ReadFile(path)
		must(err)
		if strings.Contains(string(b), projectMemoryStart) {
			t.Fatal("project mutation rewrote personal file")
		}
		return string(b) + "\n" + strings.Join(a.projectNotes(ctx, db, p.UserID, bot), "\n")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	must(err)
	_, err = f.WriteString("我的独立记忆\n")
	must(err)
	must(f.Close())
	request(projectUpdate, "PATCH", `{"member_relations":[{"bot_id":"`+bot+`","relation_description":"后端架构"}],"description":"客户归档背景","context_note":"# 公共约定\n文档目录 /docs"}`, project, "", 200)
	assertMemory := func(values ...string) {
		t.Helper()
		for _, v := range values {
			if !strings.Contains(mem(), v) {
				t.Fatalf("missing %s: %s", v, mem())
			}
		}
		if strings.Count(mem(), "- [P-001]") != 1 {
			t.Fatal(mem())
		}
	}
	assertMemory("我的独立记忆", "客户归档背景", "P-001", "后端架构")
	token := id() + id()
	a.calls[token] = testOwnerToolTurn(ctx, a, p, bot)
	cb := func(tool, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/tools/"+tool, strings.NewReader(body))
		r.SetPathValue("tool", tool)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.internalTool)).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s wanted %d got %d: %s", tool, status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	request(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") }, "PATCH", `{"name":"开发派派","summary":"开发及部署","persona":"负责研发"}`, bot, "", 200)
	if !exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND name='开发派派' AND summary='开发及部署'", p.UserID, bot) {
		t.Fatal("profile not updated")
	}
	soul, err := os.ReadFile(a.root + "/" + p.UserID + "/bots/" + bot + "/SOUL.md")
	must(err)
	if !strings.Contains(string(soul), "负责研发") {
		t.Fatal(string(soul))
	}
	cb("update_self_profile", `{"bot_id":"`+id()+`","name":"other"}`, 403)
	cb("update_project", `{"code":"P-001","name":"客户平台","description":"新目标"}`, 200)
	assertMemory("客户平台", "新目标")
	before := mem()
	cb("update_project", `{"code":"P-001","name":"客户平台"}`, 200)
	if mem() != before {
		t.Fatal("memory not idempotent")
	}
	var created map[string]any
	must(json.Unmarshal([]byte(cb("create_project", `{"name":"独立事项","relation_description":"部署负责人","context_note":"# 服务地址\nhttps://example.test"}`, 201)), &created))
	if created["code"] != "P-002" {
		t.Fatal(created)
	}
	if raw := cb("lookup_projects", `{"code":"P-002"}`, 200); !strings.Contains(raw, "独立事项") || !strings.Contains(raw, bot) || !strings.Contains(raw, "部署负责人") || !strings.Contains(raw, "example.test") {
		t.Fatal(raw)
	}
	var otherBot string
	must(db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", other).Scan(&otherBot))
	cb("update_project", `{"code":"P-001","link_bot_ids":["`+otherBot+`"]}`, 403)
	cb("update_project", `{"code":"P-001","unlink_bot_ids":["`+bot+`"]}`, 409)
	request(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "projects") }, "PATCH", `{"unlink_bot_ids":["`+bot+`"]}`, project, "", 200)
	if strings.Contains(mem(), "[P-001]") {
		t.Fatal("unlinked project visible")
	}
	cb("update_project", `{"code":"P-001","link_self":true}`, 409)
	request(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "projects") }, "PATCH", `{"link_bot_ids":["`+bot+`"]}`, project, "", 200)
	assertMemory("客户平台")
	group := request(a.projectGroups, "POST", `{"project_ids":["`+project+`","`+created["id"].(string)+`"],"member_relations":[{"bot_id":"`+bot+`","relation_description":"协调项目组"}],"context_note":"# 组约定"}`, "", "", 201)
	if group["code"] != "PG-001" || len(group["bot_ids"].([]any)) != 1 {
		t.Fatal(group)
	}
	assertMemory("PG-001", "所属项目组", "P-002", "协调项目组")
	if raw := cb("lookup_projects", `{"code":"PG-001"}`, 200); !strings.Contains(raw, "组约定") || !strings.Contains(raw, "协调项目组") {
		t.Fatal(raw)
	}
	request(a.projectGroups, "PATCH", `{"name":"客户组"}`, group["id"].(string), "", 200)
	assertMemory("客户组")
	request(a.projectGroups, "DELETE", "", group["id"].(string), "", 204)
	assertMemory("当前独立项目")
	if strings.Contains(mem(), "[PG-001]") {
		t.Fatal("deleted group visible")
	}
	request(projectDelete, "DELETE", "", project, "", 204)
	if strings.Contains(mem(), "[P-001]") {
		t.Fatal("deleted project visible")
	}
	if !a.botAccess(ctx, db, p, bot) {
		t.Fatal("member was deleted")
	}
	pr = request(projectHandler, "POST", `{"name":"下一项目"}`, "", "", 201)
	if pr["code"] != "P-003" {
		t.Fatal(pr)
	}
	exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents,allowed_repos,os_version) VALUES($1,'desktop',$2,'My computer','desktop',true,ARRAY['/fixture/Desktop'],'macOS 26.2'),($1,'phone',$2,'Phone','ios',true,'{}','iOS 26.2'),($3,'other-device','other','Other account','desktop',true,ARRAY['/private/other'],'Windows 10.0.22631')`, p.UserID, p.Subject, other)
	route := a.resolveExecution(ctx, db, p, bot, "", "")
	if route.Status != "agent_unavailable" || len(route.Options) != 0 || route.CanAssociate {
		t.Fatal(route)
	}
	if raw := cb("lookup_nodes", `{}`, 200); !strings.Contains(raw, "My computer") || strings.Contains(raw, `"allowed_repos"`) || strings.Contains(raw, "/fixture/Desktop") || !strings.Contains(raw, `"os_version":"macOS 26.2"`) || strings.Contains(raw, "/private/other") || strings.Contains(raw, "Phone") || strings.Contains(raw, "Other account") || strings.Contains(raw, "iOS 26.2") || strings.Contains(raw, "Windows 10.0.22631") {
		t.Fatal(raw)
	}
	a.calls[token] = callContext{Actor: p, Bot: bot, Permission: "plain_chat", Until: p.Expires}
	cb("dispatch_worker", `{}`, 403)
	cb("propose_project_relation", `{"action":"link_existing","code":"P-003"}`, 403)
	session := a.createChatSession(ctx, db, p, bot, "项目关系")
	propose := func(body string) projectRelationProposal {
		t.Helper()
		turn := id()
		exec(ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: session, Turn: turn, Until: p.Expires}
		var args input
		must(json.Unmarshal([]byte(body), &args))
		card := a.seedProjectRelation(ctx, a.calls[token], args)
		if card.Relation == nil {
			t.Fatal(card)
		}
		if !a.finishPlainChat(p, session, turn, "请确认项目关系", "", true) {
			t.Fatal("turn lost")
		}
		if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you", session) {
			t.Fatal("missing pending state")
		}
		return *card.Relation
	}
	answer := func(pr projectRelationProposal, choice string, status int) map[string]any {
		return request(a.answerProjectRelation, "POST", decisionInput(db, session, `{"proposal_id":"`+pr.ProposalID+`","choice":"`+choice+`"}`), session, "", status)
	}
	updateInFreshTurn := func(body string, statuses ...int) {
		t.Helper()
		// A real runtime receives a new scoped capability per model turn.
		// Do not reuse the proposal's already-fenced callback capability.
		previousToken := token
		token = id() + id()
		updateSession := a.createChatSession(ctx, db, p, bot, "更新项目")
		turn := id()
		exec(ctx, db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, updateSession, turn)
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: updateSession, Turn: turn, Until: p.Expires}
		defer func() { delete(a.calls, token); token = previousToken }()
		for _, status := range statuses {
			cb("update_project", body, status)
		}
		if !a.finishPlainChat(p, updateSession, turn, "更新项目", "", true) {
			t.Fatal("fresh update turn lost")
		}
	}
	const firstLocation = "MacBook：/work/api（服务端工程）"
	const secondLocation = "工作电脑：/projects/design（设计资料）"
	note := func() string {
		t.Helper()
		var value string
		must(db.QueryRow("SELECT context_note FROM projects WHERE user_id=$1 AND id=$2", p.UserID, pr["id"]).Scan(&value))
		return value
	}
	prop := propose(`{"action":"link_existing","code":"P-003","relation_description":"负责服务端","context_note":"` + firstLocation + `"}`)
	if exists(ctx, db, "SELECT 1 FROM project_bots WHERE user_id=$1 AND project_id=$2 AND bot_id=$3", p.UserID, pr["id"], bot) {
		t.Fatal("proposal mutated before answer")
	}
	if note() != "" {
		t.Fatal("proposal changed project context before confirmation")
	}
	foreign := httptest.NewRequest("POST", "/", strings.NewReader(`{"proposal_id":"`+prop.ProposalID+`","choice":"link_existing"}`)).WithContext(context.WithValue(ctx, contextKey{}, actor{UserID: other, Subject: "other", Expires: p.Expires}))
	foreign.SetPathValue("id", session)
	foreignW := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(a.answerProjectRelation)).ServeHTTP(foreignW, foreign)
	if foreignW.Code != 404 {
		t.Fatal(foreignW.Code)
	}
	exec(ctx, db, "DELETE FROM event_outbox WHERE user_id=$1", p.UserID)
	answer(prop, "link_existing", 200)
	for _, kind := range []string{"project.updated", "bot.updated", "session.updated"} {
		if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type=$2", p.UserID, kind) {
			t.Fatal("missing event", kind)
		}
	}
	if !strings.Contains(mem(), "负责服务端") {
		t.Fatal(mem())
	}
	if note() != firstLocation || !strings.Contains(mem(), "[P-003]") {
		t.Fatal("initial location or immutable code missing", note(), mem())
	}
	answer(prop, "link_existing", 409)
	// Append new locations and deduplicate after trimming.
	{
		prop := propose(`{"action":"link_existing","code":"P-003","relation_description":"负责服务端","context_note":"` + secondLocation + `"}`)
		answer(prop, "link_existing", 200)
		want := firstLocation + "\n\n" + secondLocation
		if note() != want {
			t.Fatalf("appended context = %q, want %q", note(), want)
		}
		prop = propose(`{"action":"link_existing","code":"P-003","relation_description":"负责服务端","context_note":"  \n` + secondLocation + `\n "}`)
		answer(prop, "link_existing", 200)
		prop = propose(`{"action":"link_existing","code":"P-003","relation_description":"负责服务端","context_note":" \n\t "}`)
		answer(prop, "link_existing", 200)
		if note() != want || strings.Count(mem(), "[P-003]") != 1 {
			t.Fatal("duplicate or empty context changed the existing project", note(), mem())
		}
		// An already-associated member uses the same server-side append
		// operation rather than sending a stale copy of the shared Markdown.
		const thirdLocation = "NAS：/shared/documents（归档资料）"
		body := `{"code":"P-003","context_note":"` + thirdLocation + `","append_context_note":true}`
		cb("update_project", body, 403) // late callback of completed proposal
		updateInFreshTurn(body, 200, 200)
		if note() != want+"\n\n"+thirdLocation {
			t.Fatal("update_project append did not preserve and deduplicate context", note())
		}
	}
	// Reject oversized merged context atomically.
	{
		previous := note()
		maxNote := strings.Repeat("x", 1<<20)
		exec(ctx, db, "UPDATE projects SET context_note=$3 WHERE user_id=$1 AND id=$2", p.UserID, pr["id"], maxNote)
		before := mem()
		prop := propose(`{"action":"link_existing","code":"P-003","relation_description":"不应修改职责","context_note":"another location"}`)
		updateInFreshTurn(`{"code":"P-003","append_context_note":true,"context_note":"another location"}`, 400)
		answer(prop, "link_existing", 400)
		if note() != maxNote || mem() != before || !exists(ctx, db, "SELECT 1 FROM project_bots WHERE user_id=$1 AND project_id=$2 AND bot_id=$3 AND relation_description='负责服务端'", p.UserID, pr["id"], bot) {
			t.Fatal("oversize confirmation must not modify the project, relation or memory")
		}
		if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you AND EXISTS(SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json->'proposal'<>'null'::jsonb)", session) {
			t.Fatal("failed confirmation cleared the pending card")
		}
		answer(prop, "skip", 200)
		exec(ctx, db, "UPDATE projects SET context_note=$3 WHERE user_id=$1 AND id=$2", p.UserID, pr["id"], previous)
	}
	// Skip discovery remembers location privately.
	{
		const skipped = "我的电脑：/work/ideas（产品方案）"
		body := `{"action":"create_and_link","name":"产品方案","context_note":"` + skipped + `","remember_skipped_location":true}`
		before := mem()
		prop := propose(body)
		if mem() != before {
			t.Fatal("proposal wrote memory before confirmation")
		}
		answer(prop, "skip", 200)
		if !strings.Contains(mem(), "暂不关联的项目位置") || !strings.Contains(mem(), skipped) || exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND name='产品方案'", p.UserID) {
			t.Fatal("skipped location must be remembered without creating a project", mem())
		}
		answer(propose(body), "skip", 200)
		prefix := "- " + time.Now().In(memoryZone).Format("2006-01-02") + " 暂不关联的项目位置："
		lines := strings.Split(mem(), "\n")
		if strings.HasPrefix(lines[0], "#") {
			lines = lines[1:]
		}
		if len(lines) == 0 || !strings.HasPrefix(lines[0], prefix) {
			t.Fatal("managed fact not prepended", mem())
		}
		if !exists(ctx, db, "SELECT 1 FROM bot_memory_events WHERE bot_id=$1 AND source_session_id=$2 AND action='remember' GROUP BY bot_id HAVING count(*)=1", bot, session) {
			t.Fatal("skip must publish one memory event")
		}
		if strings.Count(mem(), skipped) != 1 {
			t.Fatal("skip memory is not idempotent", mem())
		}
	}
	prop = propose(`{"action":"link_existing","code":"P-003","name":"卡片新项目","relation_description":"接口设计","context_note":"# Shared\n契约"}`)
	res := answer(prop, "create_and_link", 200)
	if res["code"] != "P-004" || !strings.Contains(mem(), "接口设计") {
		t.Fatal(res, mem())
	}
	if !exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND code='P-004' AND context_note=$2", p.UserID, "# Shared\n契约") || !strings.Contains(mem(), "暂不关联的项目位置") {
		t.Fatal("new project context or private memory missing after project sync")
	}
	// A group link never appends the proposal's project context.
	group = request(a.projectGroups, "POST", `{"name":"测试组","context_note":"组原始信息"}`, "", "", 201)
	prop = propose(`{"action":"link_existing","code":"` + group["code"].(string) + `","context_note":"不追加到组"}`)
	answer(prop, "link_existing", 200)
	if !exists(ctx, db, "SELECT 1 FROM project_groups WHERE user_id=$1 AND id=$2 AND context_note='组原始信息'", p.UserID, group["id"]) {
		t.Fatal("group context was modified by link_existing")
	}
	prop = propose(`{"action":"unlink","code":"P-003"}`)
	answer(prop, "unlink", 200)
	if strings.Contains(mem(), "[P-003]") {
		t.Fatal(mem())
	}
	if exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND (needs_you OR EXISTS(SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json->'proposal'<>'null'::jsonb))", session) {
		t.Fatal("pending state not cleared")
	}
	request(func(w http.ResponseWriter, r *http.Request) { a.remove(w, r, "bots") }, "DELETE", "", bot, "", 204)
	if !exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND id=$2", p.UserID, created["id"]) {
		t.Fatal("member deletion removed project")
	}
}
