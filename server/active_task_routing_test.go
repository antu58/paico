package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func TestRouteToProjectlessTaskSession(t *testing.T) {
	f := newCollaborationFixture(t)
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "无项目会话")
	task := id()
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'核对页面','doing')`, f.p.UserID, task, f.bots[0], target)
	worker := f.workerOnTask(target, f.bots[0], "desk", "running", task)
	for field, key := range map[string]string{"target_worker_id": worker, "target_session_id": target} {
		args := map[string]any{field: key, "message": "补充范围"}
		got := f.direct(f.sender, "forward_to_session", args, 202)
		if got["session_id"] != target || got["project_id"] != "" || got["status"] != "queued" {
			t.Fatalf("%s: %v", field, got)
		}
		args["project_id"] = f.project
		f.direct(f.sender, "forward_to_session", args, 403)
	}
}

func TestRouteToActiveTaskSessionScope(t *testing.T) {
	f := newCollaborationFixture(t)
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "活动会话")
	foreign := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "其他成员")
	exec(f.ctx, f.a.db, `INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)`, f.p.UserID, f.project, f.bots[0])
	worker := f.worker(target, f.bots[0], "desk", "running")
	other := f.worker(foreign, f.bots[1], "desk", "running")
	self := f.worker(f.origin, f.bots[0], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET project_id=$1 WHERE id IN ($2,$3,$4)", f.project, worker, other, self)
	call := func(ids map[string]any, status int) map[string]any {
		ids["summary"] = "补充交付范围"
		return f.direct(f.sender, "forward_to_session", ids, status)
	}
	call(map[string]any{"target_worker_id": other}, 403)
	call(map[string]any{"target_session_id": f.origin}, 403)
	call(map[string]any{"target_worker_id": worker, "target_session_id": foreign}, 403)
	call(map[string]any{"target_worker_id": worker, "project_code": "P-999"}, 403)
	call(map[string]any{}, 400)
	first := call(map[string]any{"target_session_id": target, "project_code": f.code}, 202)
	if got := call(map[string]any{"target_worker_id": worker}, 202); got["message_id"] == first["message_id"] || got["status"] != "queued" {
		t.Fatalf("unkeyed forward should be independent: %v, original: %v", got, first)
	}
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND queue_input->'source'->>'channel'='session' AND queue_input->'source'->>'worker_id'=$2`, first["message_id"], worker)
	secondWorker := f.worker(target, f.bots[0], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET project_id=$1 WHERE id=$2", f.project, secondWorker)
	if second := call(map[string]any{"target_worker_id": secondWorker}, 202); second["message_id"] == first["message_id"] {
		t.Fatal("distinct tasks in the same conversation shared a forwarding receipt")
	}
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", worker)
	call(map[string]any{"target_worker_id": worker}, 403)
}

func TestConnectorCannotForwardToOwnerProjectTask(t *testing.T) {
	for _, channel := range []string{"feishu", "wechat", "webhook"} {
		t.Run(channel, func(t *testing.T) {
			f := newIMFixture(t)
			configureTestCLI(f.a)
			target := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bot, "项目会话")
			project, busyTurn := id(), id()
			exec(f.ctx, f.a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'客户门户')`, f.p.UserID, project)
			cf := collaborationFixture{t: t, ctx: f.ctx, a: f.a, p: f.p}
			task := id()
			exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,description,status) VALUES($1,$2,$3,$4,$5,'核对页面','检查登录页面','doing')`, f.p.UserID, task, project, f.bot, target)
			worker := cf.worker(target, f.bot, "cloud", "succeeded")
			exec(f.ctx, f.a.db, `UPDATE workers SET project_id=$1,task_title='核对页面',task_description='检查登录页面',task_id=$3 WHERE id=$2`, project, worker, task)
			drainDomainEvents(f.ctx, f.a)
			exec(f.ctx, f.a.db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1", worker) // receipt already handled in this fixture
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", target, busyTurn)
			var submit func(text string) string

			if channel == "webhook" {
				t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("k", 32))
				path := "/api/v1/bots/" + f.bot + "/connectors"
				c := connectorView{}
				must(json.Unmarshal(callPlatform(t, f.a, "POST", path, "createBotConnector", `{"kind":"webhook","inbound_enabled":true,"enabled":true,"name":"入口","permission":"analyze_only"}`, false, 201).Body.Bytes(), &c))
				submit = func(text string) string {
					body := mustJSON(map[string]string{"event": text})
					req := httptest.NewRequest("POST", "/api/v1/webhooks/inbound/"+c.Config["public_id"].(string), bytes.NewReader(body))
					req.Header = webhookdriver.SampleHeaders("standard", c.InboundSecret, id(), body, time.Now())
					req.RemoteAddr = f.a.gatewayIP + ":1234"
					response := httptest.NewRecorder()
					f.a.handler().ServeHTTP(response, req)
					if response.Code != 202 {
						t.Fatalf("webhook admission: %s", response.Body)
					}
					return platformObject(t, response)["session_id"].(string)
				}
			} else {
				event := f.external(channel, "p2p")
				submit = func(text string) string { _, session := f.submit(event, text); return session }
			}
			runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Error("external request reached model before approval")
			}))
			defer runtime.Close()
			f.a.runtimeURL = runtime.URL
			source := submit("修改验收范围")
			if f.a.foregroundDispatcher().claim(f.ctx) != nil {
				t.Fatal("unapproved request queued a model turn")
			}
			cf.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input->'source'->>'kind'='forward')`, target)
			cf.fact("SELECT FROM admissions WHERE scope_json->>'thread'=$1 AND status='pending'", source)
			cf.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", target, busyTurn)
			if submit("普通问候") != source {
				t.Fatal("unrelated input changed the external session")
			}
			cf.fact("SELECT FROM admissions WHERE scope_json->>'thread'=$1 AND status='pending' HAVING count(distinct session_id)=2", source)
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", target)
			if f.a.foregroundDispatcher().claim(f.ctx) != nil {
				t.Fatal("unrelated input queued another forward")
			}
			// Each approval must produce its own real answer, not turn the
			// original channel or the owner's busy project into a new grant.
			approved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in map[string]any
				must(json.NewDecoder(r.Body).Decode(&in))
				prompt := in["message"].(string)
				for _, field := range []string{target, task, "P-001", "检查登录页面", "核对页面", worker} {
					if strings.Contains(prompt, field) {
						t.Error("private project leaked into admitted turn")
					}
				}
				token := in["token"].(string)
				cf.tool(token, "create_project_task", map[string]any{"project_code": "P-001", "title": "Unauthorized"}, 403)
				cf.tool(token, "update_project_task", map[string]any{"task_id": task, "status": "done"}, 403)
				cf.tool(token, "forward_to_session", map[string]any{"target_task_id": task, "message": "transfer"}, 403)
				reply := "在当前会话答复"
				if strings.Contains(prompt, "修改验收范围") {
					reply = "请主人在工作台决定"
				}
				jsonOut(w, 200, map[string]string{"text": reply})
			}))
			defer approved.Close()
			f.a.runtimeURL = approved.URL
			for _, pair := range [][2]string{{"修改验收范围", "请主人在工作台决定"}, {"普通问候", "在当前会话答复"}} {
				var approval, session, bound, decision string
				must(f.a.db.QueryRow(`SELECT id,session_id,task_id,decision_id FROM admissions WHERE scope_json->>'thread'=$1 AND strpos(scope_json->>'goal',$2)>0 AND status='pending'`, source, pair[0]).Scan(&approval, &session, &bound, &decision))
				callPlatform(t, f.a, "POST", "/api/v1/sessions/"+session+"/approvals/"+approval, "answerApproval", string(mustJSON(map[string]string{"task_id": bound, "activity_id": decision, "decision": "allow"})), false, 200)
				job := f.a.collaborationDispatcher().claim(f.ctx)
				if job == nil || job.Session != session || session == target || session == source {
					t.Fatal("wrong admitted session")
				}
				f.a.collaborationDispatcher().runJob(f.ctx, job)
				f.a.settleIngress(f.ctx)
				cf.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content=$2 AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(session_messages.session_id,session_messages.id)) HAVING count(*)=1", session, pair[1])
			}
			cf.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
			cf.fact(`SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input#>>'{source,kind}'='forward')`, target)
			cf.fact(`SELECT FROM admissions WHERE scope_json->>'thread'=$1 AND finalized_at IS NOT NULL HAVING count(*) FILTER(WHERE parent_admission_id IS NULL)=2`, source)
		})
	}
}
