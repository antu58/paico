package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestAuditBaselineConstraints(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	db := a.db
	user := a.initUser(ctx, "platform-owner")
	rec, deleted, active, manual := id(), id(), id(), id()
	exec(ctx, db, "INSERT INTO recommended_skills(id,slug,name,content,content_hash) VALUES($1,'fixture','Same name','rec',$2)", rec, digest("rec"))
	exec(ctx, db, "INSERT INTO skills(user_id,id,name,recommended_skill_id,deleted_at) VALUES($1,$2,'Same name',$5,now()),($1,$3,'Same name',$5,NULL),($1,$4,'Same name',NULL,NULL)", user, deleted, active, manual, rec)
	if _, err := db.Exec("INSERT INTO skills(user_id,id,name,recommended_skill_id) VALUES($1,$2,'Duplicate',$3)", user, id(), rec); err == nil {
		t.Fatal("partial unique index did not prevent duplicate active copy")
	}
	// Registration clears the obsolete directory metadata rather than exposing it.
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,allowed_repos) VALUES($1,'device','platform-owner','Device',ARRAY['/fixture'])", user)
	callPlatform(t, a, "POST", "/api/v1/nodes/register-device", "registerDevice", `{"node_id":"device","name":"Device","device_type":"desktop"}`, false, 200)
	if !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device' AND allowed_repos='{}'", user) {
		t.Fatal("directory metadata not cleared on registration")
	}
	must(migrate(db))
	exec(ctx, db, "DELETE FROM recommended_skills WHERE id=$1", rec)
	for _, skill := range []string{deleted, active, manual} {
		if !exists(ctx, db, "SELECT 1 FROM skills WHERE id=$1 AND recommended_skill_id IS NULL", skill) {
			t.Fatal("personal copy lost or dangling recommendation", skill)
		}
	}
}

func TestAuditRecommendedInstallConcurrencyAndPublicCatalogue(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	rec := platformObject(t, callPlatform(t, a, "POST", "/api/v1/admin/recommended-skills", "", `{"slug":"same","name":"Same name","content":"recommended body","files":[{"path":"references/fixture.md","content":"attachment"}]}`, true, 201))["id"].(string)
	callPlatform(t, a, "POST", "/api/v1/skills", "create_skills", `{"name":"Same name","content":"manual body"}`, false, 201)
	detailPath := "/api/v1/recommended-skills/" + rec
	detail := func() map[string]any {
		return platformObject(t, callPlatform(t, a, "GET", detailPath, "getRecommendedSkill", "", false, 200))
	}
	if got := detail(); got["installed"] != false {
		t.Fatal("same-name manual skill deemed installed", got)
	}
	before := a.cloudStorage(ctx, a.db, user).UsedBytes
	var wg sync.WaitGroup
	type result struct {
		status int
		id     string
	}
	results := make(chan result, 8)
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", detailPath+"/install", nil).WithContext(context.WithValue(ctx, contextKey{}, p))
			r.SetPathValue("id", rec)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(a.installRecommendedSkill)).ServeHTTP(w, r)
			var obj map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &obj)
			key, _ := obj["id"].(string)
			results <- result{w.Code, key}
		}()
	}
	wg.Wait()
	close(results)
	created := 0
	skill := ""
	for result := range results {
		if result.status == 201 {
			created++
		} else if result.status != 200 {
			t.Fatalf("unexpected response: %+v", result)
		}
		if result.id == "" || (skill != "" && result.id != skill) {
			t.Fatalf("multiple copies: %s, %+v", skill, result)
		}
		skill = result.id
	}
	if created != 1 || a.cloudStorage(ctx, a.db, user).UsedBytes-before != int64(len("recommended bodyattachment")) {
		t.Fatal("concurrent install duplicated quota or rows", created)
	}
	callPlatform(t, a, "PATCH", "/api/v1/skills/"+skill, "update_skills", `{"name":"Independently renamed"}`, false, 200)
	callPlatform(t, a, "PATCH", "/api/v1/admin/recommended-skills/"+rec, "", `{"name":"Catalogue renamed"}`, true, 200)
	if got := detail(); got["installed"] != true || got["installed_skill_id"] != skill {
		t.Fatal("immutable install origin lost", got)
	}
	snapshot := platformObject(t, callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 200))
	found := false
	for _, row := range snapshot["skills"].([]any) {
		s := row.(map[string]any)
		if s["id"] == skill {
			found = s["recommended_skill_id"] == rec
		}
	}
	if !found {
		t.Fatal("workspace did not return immutable ID")
	}
	project, token := id(), id()+id()
	exec(ctx, a.db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Shared')", user, project)
	a.calls[token] = callContext{Actor: p, Bot: bot, Permission: "read_only", External: true, Project: project, Until: p.Expires}
	tool := func(name string, status int) string {
		r := httptest.NewRequest("POST", "/internal/tools/"+name, strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if raw := tool("list_recommended_skills", 200); !strings.Contains(raw, rec) || strings.Contains(raw, "installed") || strings.Contains(raw, skill) {
		t.Fatal("external catalogue leaked account state", raw)
	}
	for _, name := range []string{"lookup_nodes", "list_agents", "dispatch_worker"} {
		tool(name, 403)
	}
	callPlatform(t, a, "DELETE", "/api/v1/skills/"+skill, "delete_skills", "", false, 204)
	if got := detail(); got["installed"] != false {
		t.Fatal(got)
	}
	reinstalled := platformObject(t, callPlatform(t, a, "POST", detailPath+"/install", "installRecommendedSkill", "", false, 201))
	if reinstalled["id"] == skill || reinstalled["recommended_skill_id"] != rec {
		t.Fatal(reinstalled)
	}
}

func TestAuditDeletedSkillRetainedUntilLastWorkerTerminal(t *testing.T) {
	a := platformTestApp(t)
	configureTestCLI(a)
	ctx := context.Background()
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return callPlatform(t, a, method, path, op, body, false, status)
	}
	rec := platformObject(t, callPlatform(t, a, "POST", "/api/v1/admin/recommended-skills", "", `{"slug":"retained","content":"skill snapshot","files":[{"path":"references/doc.md","content":"attachment"}]}`, true, 201))["id"].(string)
	before := a.cloudStorage(ctx, a.db, user).UsedBytes
	skill := platformObject(t, call("POST", "/api/v1/recommended-skills/"+rec+"/install", "installRecommendedSkill", "", 201))["id"].(string)
	dir := filepath.Join(a.root, user, "skill-files", skill)
	call("POST", "/api/v1/bots/"+bot+"/skills", "mountSkill", fmt.Sprintf(`{"skill_id":%q}`, skill), 204)
	bytes := int64(len("skill snapshotattachment"))
	if a.cloudStorage(ctx, a.db, user).UsedBytes-before != bytes {
		t.Fatal("initial skill quota mismatch")
	}
	// Two different workers pin the same immutable version. One is on a
	// disconnected device; the other is a cloud worker waiting for confirmation.
	exec(ctx, a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,connection_id,online) VALUES($1,'device',$2,'Device','server','generation',true)", user, p.Subject)
	connectCloud, closeCloud := reauditSocket(t, a, p, "claude")
	cloudSocket := connectCloud("cloud")
	defer closeCloud(cloudSocket, "cloud")
	var generation string
	must(a.db.QueryRow("SELECT connection_id FROM agent_nodes WHERE user_id=$1 AND id='cloud'", user).Scan(&generation))
	local, cloud := id(), id()
	firstSession, secondSession := id(), id()
	for _, c := range []struct{ worker, session, node, engine string }{{local, firstSession, "device", "codex"}, {cloud, secondSession, "cloud", "claude"}} {
		exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id,status) VALUES($1,$2,$3,'running')", c.session, user, bot)
		exec(ctx, a.db, "INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,session_id,status) VALUES($1,$2,$3,$4,$5,$6,'test',$7,'running')", user, c.worker, bot, p.Subject, c.node, c.engine, c.session)
		exec(ctx, a.db, "INSERT INTO worker_skills VALUES($1,$2,$3,1)", user, c.worker, skill)
	}
	question := protocol.WorkerQuestionPayload{Kind: "decision", Title: "继续？", Summary: "需要确认", Options: []protocol.WorkerOption{{ID: "retry", Label: "继续", Style: "primary"}}}
	if !a.workerQuestion(ctx, user, "device", "generation", local, &question, "local-session") || !a.workerQuestion(ctx, user, "cloud", generation, cloud, &question, "cloud-session") {
		t.Fatal("fixture question failed")
	}
	exec(ctx, a.db, "UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id='device'", user)
	// A foreground runtime may own the quota lease while this task is
	// suspended. Soft deletion must not wait for that unrelated writer.
	release := a.quotaWriteLock(ctx, user)
	call("DELETE", "/api/v1/skills/"+skill+"?confirm=true", "delete_skills", "", 204)
	release()
	call("GET", "/api/v1/skills/"+skill, "get_skills", "", 404)
	if !exists(ctx, a.db, "SELECT 1 FROM skills WHERE id=$1 AND deleted_at IS NOT NULL AND retired_at IS NULL", skill) || a.cloudStorage(ctx, a.db, user).UsedBytes-before != bytes {
		t.Fatal("deletion did not keep active pin quota")
	}
	download := func(worker, file string, status int) string {
		t.Helper()
		path := "/api/v1/workers/" + worker + "/skills/" + skill + "/1"
		if file != "" {
			path += "?file=" + url.QueryEscape(file)
		}
		return call("GET", path, "downloadSkill", "", status).Body.String()
	}
	for _, worker := range []string{local, cloud} {
		if download(worker, "", 200) != "skill snapshot" || download(worker, "references/doc.md", 200) != "attachment" {
			t.Fatal("waiting worker lost pinned snapshot", worker)
		}
	}
	download(id(), "", 404)
	qid := func(worker string) string {
		var key string
		must(a.db.QueryRow("SELECT pending_question_id FROM workers WHERE id=$1", worker).Scan(&key))
		return key
	}
	decide := func(session, worker, option string) {
		t.Helper()
		call("POST", "/api/v1/sessions/"+session+"/worker-decision", "answerWorkerDecision", decisionInput(a.db, session, fmt.Sprintf(`{"worker_id":%q,"question_id":%q,"option_id":%q}`, worker, qid(worker), option)), 200)
	}
	decide(firstSession, local, "cancel")
	if !exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE worker_id=$1 AND command_type='worker_cancel' AND delivered_at IS NULL", local) || a.cloudStorage(ctx, a.db, user).UsedBytes-before != bytes {
		t.Fatal("first termination did not preserve the other pin")
	}
	download(local, "", 404)
	if download(cloud, "references/doc.md", 200) != "attachment" {
		t.Fatal("cloud pin lost")
	}

	// Reconnect while the cloud pin still exists: the cancellation is
	// replayed but a premature retire_skill must not appear.
	socketServer := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	defer socketServer.Close()
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(socketServer.URL, "http", "ws", 1), nil)
	must(err)
	defer func() {
		ws.Close()
		until := time.Now().Add(3 * time.Second)
		for !exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device' AND NOT online", user) && time.Now().Before(until) {
			time.Sleep(time.Millisecond * 10)
		}
	}()
	must(ws.WriteJSON(protocol.Message{Type: "register", UserID: user, NodeID: "device", Name: "Device", Engines: []string{"codex"}}))
	read := func(kind string) protocol.Message {
		t.Helper()
		var m protocol.Message
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		must(ws.ReadJSON(&m))
		if m.Type != kind {
			t.Fatalf("wanted %s got %+v", kind, m)
		}
		return m
	}
	read("registered")
	if m := read(protocol.WorkerCancel); m.WorkerID != local {
		t.Fatal(m)
	}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	read("heartbeat")
	decide(secondSession, cloud, "retry")
	resume := reauditReadCommand(t, cloudSocket, protocol.WorkerResume)
	if resume.Job.SessionRef != "cloud-session" || len(resume.Job.Skills) != 1 || len(resume.Job.Skills[0].References) != 1 {
		t.Fatal(resume)
	}
	must(cloudSocket.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: cloud, Status: "failed", Log: "test"}))
	deadline := time.Now().Add(5 * time.Second)
	for !exists(ctx, a.db, "SELECT 1 FROM skills WHERE id=$1 AND retired_at IS NOT NULL", skill) || a.cloudStorage(ctx, a.db, user).UsedBytes != before || !exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='cloud_storage.updated'", user) {
		if time.Now().After(deadline) {
			t.Fatal("last terminal worker did not release storage")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status='failed'", cloud) || exists(ctx, a.db, "SELECT 1 FROM skill_versions WHERE skill_id=$1", skill) || !exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='cloud_storage.updated'", user) {
		t.Fatal("terminal reclamation did not converge")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("attachment directory was not removed", err)
	}
	download(cloud, "references/doc.md", 404)
	if m := read("retire_skill"); m.SkillID != skill || m.Version != 0 {
		t.Fatal("wrong retirement", m)
	}
}
