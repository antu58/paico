package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestProjectActiveTaskLifecycle(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	project, turn := id(), id()
	var code, botName string
	must(a.db.QueryRow("INSERT INTO projects(user_id,id,name) VALUES($1,$2,'港口') RETURNING code", p.UserID, project).Scan(&code))
	must(a.db.QueryRow("SELECT name FROM bots WHERE user_id=$1 AND id=$2", p.UserID, bot).Scan(&botName))
	session := a.createChatSession(ctx, a.db, p, bot, "会话 A")
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
	f := collaborationFixture{t: t, a: a, ctx: ctx, p: p}
	token := f.cap(p, bot, session, turn)
	deviceTurnInput(ctx, a.db, session, turn, id())
	connect, closeSocket := reauditSocket(t, a, p, "codex")
	ws := connect("device-a")
	defer closeSocket(ws, "device-a")
	exec(ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'device-a',$2,'codex','Codex',true,true)", p.UserID, id())
	exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='device-a'", p.UserID)

	get := func(path, op string) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, "GET", path, op, "", false, 200))
	}
	snapshot := func() map[string]any { return get("/api/v1/workspace", "workspaceSnapshot") }
	base := snapshot()["cursor"].(string)
	task := "核对码头文件 token=sample-private-value " + strings.Repeat("港", 400)
	result := f.tool(token, "dispatch_worker", map[string]any{"project_code": strings.ToLower(code), "node_id": "device-a", "task": task}, 202)
	worker := result["worker_id"].(string)
	if msg := readSharedDispatch(t, ws); msg.Job.ProjectID != project || msg.Job.ID != worker || msg.Job.Task != task {
		t.Fatal("device received a different job", msg.Job)
	}
	f.fact("SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND project_id=$3 AND session_id=$4 AND task_description NOT LIKE '%sample-private-value%'", p.UserID, worker, project, session)

	nodeName, sessionTitle := "Device", "会话 A"
	assertCards := func(status string) {
		t.Helper()
		res := get("/api/v1/projects/"+project+"/active-tasks", "listProjectActiveTasks")
		cards := res["active_tasks"].([]any)
		if got := f.tool(token, "list_project_active_tasks", map[string]any{"project_code": code, "project_id": project, "bot_id": bot}, 200)["active_tasks"]; !reflect.DeepEqual(got, cards) {
			t.Fatalf("tool cards %v, endpoint %v", got, cards)
		}
		delta := get("/api/v1/workspace/delta?since="+url.QueryEscape(base), "workspaceDelta")
		base = delta["cursor"].(string)
		for _, data := range []map[string]any{snapshot(), delta} {
			projects, ok := data["projects"].([]any)
			if !ok || len(projects) != 1 || !reflect.DeepEqual(projects[0].(map[string]any)["active_tasks"], cards) {
				t.Fatalf("projects projection %v, endpoint %v", data["projects"], cards)
			}
		}
		if status == "" {
			if len(cards) != 0 {
				t.Fatal("terminal card persisted", cards)
			}
			return
		}
		if len(cards) != 1 {
			t.Fatalf("expected one %s card: %v", status, cards)
		}
		card := cards[0].(map[string]any)
		want := map[string]string{"worker_id": worker, "project_id": project, "project_code": code, "project_name": "港口", "bot_id": bot, "bot_name": botName, "node_id": "device-a", "node_name": nodeName, "session_id": session, "session_title": sessionTitle, "status": status}
		for k, v := range want {
			if card[k] != v {
				t.Errorf("%s: got %v, want %s", k, card[k], v)
			}
		}
		for key, max := range map[string]int{"title": 72, "description": 360} {
			value := card[key].(string)
			if !strings.Contains(value, "核对码头") || !strings.Contains(value, "已脱敏") || strings.Contains(value, "sample-private-value") || len([]rune(value)) != max {
				t.Errorf("invalid %s: %s", key, value)
			}
		}
		if card["created_at"] == nil || card["updated_at"] == nil || (card["started_at"] == nil) != (status == "queued") {
			t.Fatal("wrong timestamps", card)
		}
	}
	assertCards("queued")
	wantSummary := func(count int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/tools/lookup_projects", strings.NewReader(string(mustJSON(map[string]string{"code": code}))))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		var found []struct {
			Count int              `json:"active_task_count"`
			Cards []map[string]any `json:"active_tasks"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &found))
		if len(found) != 1 || found[0].Count != count || len(found[0].Cards) != count {
			t.Fatal("lookup lost activity", w.Body.String())
		}
		if count == 1 && (len(found[0].Cards[0]) != 8 || found[0].Cards[0]["worker_id"] != worker || found[0].Cards[0]["session_id"] != session) {
			t.Fatal("invalid compact card", found[0])
		}
	}
	wantSummary(1)
	// Rename each denormalized card label separately. The next delta must
	// contain the project even when the worker row itself did not change.
	for _, change := range []struct{ query, id, field, value string }{
		{"UPDATE agent_nodes SET name=$3 WHERE user_id=$1 AND id=$2", "device-a", "node_name", "开发机"},
		{"UPDATE bot_sessions SET title=$3 WHERE user_id=$1 AND id=$2", session, "session_title", "港口会话"},
		{"UPDATE bots SET name=$3 WHERE user_id=$1 AND id=$2", bot, "bot_name", "新成员名"},
	} {
		exec(ctx, a.db, change.query, p.UserID, change.id, change.value)
		delta := get("/api/v1/workspace/delta?since="+url.QueryEscape(base), "workspaceDelta")
		cards := delta["projects"].([]any)[0].(map[string]any)["active_tasks"].([]any)
		if cards[0].(map[string]any)[change.field] != change.value {
			t.Fatal("stale card", cards)
		}
		base = delta["cursor"].(string)
	}
	nodeName, sessionTitle, botName = "开发机", "港口会话", "新成员名"
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: worker}))
	reauditHeartbeat(t, ws)
	assertCards("running")
	reauditAsk(t, a, p, "device-a", worker)
	assertCards("waiting_user")
	f.tool(token, "cancel_worker", map[string]any{"worker_id": worker}, 200)
	assertCards("")
	wantSummary(0)
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND project_id=$2 AND status='canceled'", worker, project)
	f.fact("SELECT 1 FROM event_outbox WHERE type='project.updated' AND user_id=$1 AND resource_id=$2 AND payload->>'worker_id'=$3", p.UserID, project, worker)
}

func TestProjectActiveTaskAuthorizationAndLegacyCards(t *testing.T) {
	f := newCollaborationFixture(t)
	user, member := f.p.UserID, f.bots[0]
	// A model cannot attach a task to another member's unrelated project.
	f.tool(f.sender, "dispatch_worker", map[string]any{"project_code": f.code, "task": "核对"}, 403)
	f.tool(f.sender, "dispatch_worker", map[string]any{"project_id": id(), "project_code": f.code, "task": "核对"}, 400)
	f.tool(f.sender, "list_project_active_tasks", map[string]any{"project_code": "PG-001"}, 400)
	newCard := func(task string) string {
		key := id()
		exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,user_subject,project_id,node_id,engine,task)
			VALUES($1,$2,$3,$4,$5,'desk','claude',$6)`, user, key, member, f.p.Subject, f.project, task)
		return key
	}
	first := newCard("旧记录 Bearer private-fixture")
	t.Setenv("FIXTURE_PASSWORD", "dont-expose-fixture")
	last := newCard("旧卡 https://admin:sensitive-url@host.example/path dont-expose-fixture")
	key := id()
	exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task)
		VALUES($1,$2,$3,$4,'desk','claude','unbound')`, user, key, member, f.p.Subject)
	list := f.tool(f.sender, "list_project_active_tasks", nil, 200)["active_tasks"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["worker_id"] != last || list[1].(map[string]any)["worker_id"] != first || strings.Contains(string(mustJSON(list)), "private-fixture") || strings.Contains(string(mustJSON(list)), "sensitive-url") || strings.Contains(string(mustJSON(list)), "dont-expose-fixture") || list[1].(map[string]any)["session_id"] != nil {
		t.Fatal("legacy tasks, filtering or sort", list)
	}
	if len(f.tool(f.sender, "list_project_active_tasks", map[string]any{"bot_id": f.bots[1]}, 200)["active_tasks"].([]any)) != 0 {
		t.Fatal("bot filter ignored")
	}
	for _, status := range []string{"failed", "succeeded"} {
		exec(f.ctx, f.a.db, `UPDATE workers SET status=$2 WHERE id=$1`, last, status)
		if len(f.tool(f.sender, "list_project_active_tasks", nil, 200)["active_tasks"].([]any)) != 1 {
			t.Fatal("terminal visible", status)
		}
	}
	if title, descr := f.a.taskCardText("已选标题", "摘要 password='sensitive'", "原文"); title != "已选标题" || strings.Contains(descr, "sensitive") || !strings.Contains(descr, "摘要") {
		t.Fatal(title, descr)
	}
}
