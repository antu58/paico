package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func TestRouteToProjectlessTaskSession(t *testing.T) {
	f := newCollaborationFixture(t)
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "无项目会话")
	worker, task := f.worker(target, f.bots[0], "desk", "running"), id()
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'核对页面','doing')`, f.p.UserID, task, f.bots[0], target)
	exec(f.ctx, f.a.db, "UPDATE workers SET task_id=$2,project_id=NULL WHERE id=$1", worker, task)
	for field, key := range map[string]string{"target_worker_id": worker, "target_session_id": target} {
		args := map[string]any{field: key, "message": "补充范围"}
		got := f.tool(f.sender, "route_to_active_task_session", args, 202)
		if got["session_id"] != target || got["project_id"] != "" || got["status"] != "queued" {
			t.Fatalf("%s: %v", field, got)
		}
		args["project_id"] = f.project
		f.tool(f.sender, "route_to_active_task_session", args, 403)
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
		return f.tool(f.sender, "route_to_active_task_session", ids, status)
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

func TestConnectorRoutesProjectTask(t *testing.T) {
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
			exec(f.ctx, f.a.db, "DELETE FROM bot_collaboration_turns WHERE worker_id=$1", worker) // receipt already handled in this fixture
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", target, busyTurn)
			var submit func(text string) string
			var work func(context.Context) bool
			if channel == "webhook" {
				t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("k", 32))
				path := "/api/v1/bots/" + f.bot + "/webhooks"
				c := protocol.BotWebhookCredential{}
				must(json.Unmarshal(callPlatform(t, f.a, "POST", path, "createBotWebhook", `{"name":"入口","permission":"auto_dispatch"}`, false, 201).Body.Bytes(), &c))
				submit = func(text string) string {
					body := mustJSON(map[string]string{"event": text})
					req := httptest.NewRequest("POST", "/api/v1/webhooks/inbound/"+c.Webhook.PublicID, bytes.NewReader(body))
					req.Header = webhookdriver.SampleHeaders("standard", c.Secret, id(), body, time.Now())
					req.RemoteAddr = f.a.gatewayIP + ":1234"
					response := httptest.NewRecorder()
					f.a.handler().ServeHTTP(response, req)
					if response.Code != 202 {
						t.Fatalf("webhook admission: %s", response.Body)
					}
					return platformObject(t, response)["session_id"].(string)
				}
				work = f.a.webhookDispatcher().work
			} else {
				event := f.external(channel, "p2p")
				submit = func(text string) string { _, session := f.submit(event, text); return session }
				work = f.a.imDispatcher().workModel
			}
			runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in map[string]any
				must(json.NewDecoder(r.Body).Decode(&in))
				prompt := in["message"].(string)
				reply := "在当前会话答复"
				if r.URL.Path == "/chat" {
					if !strings.Contains(prompt, "本会话活动任务") || !strings.Contains(prompt, worker) || !strings.Contains(prompt, channel) {
						t.Errorf("target context: %s", prompt)
					}
					reply = "已在原项目会话处理"
				} else {
					for _, field := range []string{target, task, "P-001", "检查登录页面", "核对页面", worker} {
						if !strings.Contains(prompt, field) {
							t.Errorf("missing %s in connector task context", field)
						}
					}
					if strings.Contains(prompt, "修改验收范围") {
						// Actual connector capability: forwarding is allowed but
						// ownership of the parent task cannot be manufactured.
						for name, args := range map[string]map[string]string{
							"create_project_task": {"project_code": "P-001", "title": "Unauthorized"},
							"update_project_task": {"task_id": task, "status": "done"},
						} {
							request := httptest.NewRequest("POST", "/internal/tools/"+name, bytes.NewReader(mustJSON(args)))
							request.Header.Set("Authorization", "Bearer "+in["token"].(string))
							denied := httptest.NewRecorder()
							f.a.handler().ServeHTTP(denied, request)
							if denied.Code != 403 {
								t.Errorf("external %s returned %d: %s", name, denied.Code, denied.Body)
							}
						}
						args := map[string]string{"target_task_id": task, "project_code": "P-001", "message": "请补充验收清单"}
						req := httptest.NewRequest("POST", "/internal/tools/forward_to_session", bytes.NewReader(mustJSON(args)))
						req.Header.Set("Authorization", "Bearer "+in["token"].(string))
						response := httptest.NewRecorder()
						f.a.handler().ServeHTTP(response, req)
						if response.Code != 202 || !strings.Contains(response.Body.String(), target) {
							t.Errorf("forward returned %d: %s", response.Code, response.Body)
						}
						reply = "已同步至项目 P-001 的任务会话"
					}
				}
				jsonOut(w, 200, map[string]string{"text": reply})
			}))
			defer runtime.Close()
			f.a.runtimeURL = runtime.URL
			source := submit("修改验收范围")
			if !work(f.ctx) || f.a.foregroundDispatcher().claim(f.ctx) != nil {
				t.Fatal("busy target was not serialized")
			}
			cf.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND queue_input->'source' @> jsonb_build_object('session_id',$2::text,'channel',$3::text,'kind','forward','target_task_id',$4::text) AND status='queued' AND turn_id IS NULL`, target, source, channel, task)
			cf.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND content='已同步至项目 P-001 的任务会话' AND role='assistant'", source)
			cf.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", target, busyTurn)
			if submit("普通问候") != source || !work(f.ctx) {
				t.Fatal("unrelated input changed the external session")
			}
			cf.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='在当前会话答复'", source)
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", target)
			job := f.a.foregroundDispatcher().claim(f.ctx)
			if job == nil || job.session != target {
				t.Fatal("queued forward was not claimed in original session")
			}
			f.a.runBackgroundForeground(f.ctx, job)
			cf.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='已在原项目会话处理' AND reply_to_message_id=$2", target, job.messageID)
			if f.a.foregroundDispatcher().claim(f.ctx) != nil {
				t.Fatal("unrelated input queued another forward")
			}
		})
	}
}
