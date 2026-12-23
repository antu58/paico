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

	p := actor{UserID: a.testOwner(t, "owner"), Subject: "owner", Expires: time.Now().Add(time.Hour)}
	other := a.testOwner(t, "other")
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
	if pr["code"] != "P-001" || pr["node_ids"] != nil {
		t.Fatal(pr)
	}
	member := request(memberHandler, "POST", `{"host_node_id":"fixture-host","description":"帮我开发客户归档系统"}`, "", "", 201)
	bot := member["id"].(string)
	if member["project_id"] != nil || member["group_id"] != nil || member["is_protected"] != nil || member["summary"] == "" {
		t.Fatal(member)
	}
	request(projectUpdate, "PATCH", `{"description":"客户归档背景","context_note":"# 公共约定\n文档目录 /docs"}`, project, "", 200)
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
	if !exists(ctx, db, "SELECT FROM bots WHERE id=$1 AND persona='负责研发'", bot) {
		t.Fatal("profile persona not updated")
	}
	cb("update_self_profile", `{"bot_id":"`+id()+`","name":"other"}`, 403)
	cb("update_project", `{"code":"P-001","name":"客户平台","description":"新目标"}`, 200)
	for range 2 {
		cb("update_project", `{"code":"P-001","context_note":"环境 A","append_context_note":true}`, 200)
	}
	if !exists(ctx, db, "SELECT FROM projects WHERE id=$1 AND context_note=$2", project, "# 公共约定\n文档目录 /docs\n\n环境 A") {
		t.Fatal("lost or duplicated shared notes")
	}
	var created map[string]any
	must(json.Unmarshal([]byte(cb("create_project", `{"name":"独立事项","context_note":"# 服务地址\nhttps://example.test"}`, 201)), &created))
	if created["code"] != "P-002" {
		t.Fatal(created)
	}
	if raw := cb("lookup_projects", `{"code":"P-002"}`, 200); !strings.Contains(raw, "独立事项") || !strings.Contains(raw, "example.test") {
		t.Fatal(raw)
	}
	group := request(a.projectGroups, "POST", `{"project_ids":["`+project+`","`+created["id"].(string)+`"],"context_note":"# 组约定"}`, "", "", 201)
	if group["code"] != "PG-001" || len(group["project_ids"].([]any)) != 2 {
		t.Fatal(group)
	}
	if raw := cb("lookup_projects", `{"code":"PG-001"}`, 200); !strings.Contains(raw, "组约定") {
		t.Fatal(raw)
	}
	request(a.projectGroups, "PATCH", `{"name":"客户组"}`, group["id"].(string), "", 200)
	request(a.projectGroups, "DELETE", "", group["id"].(string), "", 204)
	if exists(ctx, db, "SELECT FROM projects WHERE group_id=$1", group["id"]) {
		t.Fatal("group still assigned")
	}
	request(projectDelete, "DELETE", "", project, "", 204)
	if exists(ctx, db, "SELECT FROM projects WHERE id=$1", project) {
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
	exec(ctx, db, "UPDATE node_agents SET enabled=false,ready=false WHERE user_id=$1 AND node_id='fixture-host'", p.UserID)
	route := a.resolveExecution(ctx, db, p, bot, "", "")
	if route.Status != "agent_unavailable" || len(route.Options) != 0 || route.CanAssociate {
		t.Fatal(route)
	}
	if raw := cb("lookup_nodes", `{}`, 200); !strings.Contains(raw, "My computer") || strings.Contains(raw, `"allowed_repos"`) || strings.Contains(raw, "/fixture/Desktop") || !strings.Contains(raw, `"os_version":"macOS 26.2"`) || strings.Contains(raw, "/private/other") || strings.Contains(raw, "Phone") || strings.Contains(raw, "Other account") || strings.Contains(raw, "iOS 26.2") || strings.Contains(raw, "Windows 10.0.22631") {
		t.Fatal(raw)
	}
	a.calls[token] = callContext{Actor: p, Bot: bot, Permission: "plain_chat", Until: p.Expires}
	cb("dispatch_worker", `{}`, 403)
	request(func(w http.ResponseWriter, r *http.Request) { a.remove(w, r, "bots") }, "DELETE", "", bot, "", 204)
	if !exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND id=$2", p.UserID, created["id"]) {
		t.Fatal("member deletion removed project")
	}
}
