package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func (f *collaborationFixture) approveConnectorSend(token string, args map[string]any, code int) {
	t := f.t
	t.Helper()
	call := f.a.calls[token]
	item := digest(id())
	envelope := map[string]any{"action": "connectors.send", "input": args}
	req := map[string]any{"operation": "tool", "target": "skiff", "action": "connectors.send", "args_digest": digest(string(mustJSON(envelope))), "item_digest": item, "timeout_seconds": 5, "connector_id": args["connector_id"]}
	if args["session_id"] != nil {
		req["session_id"] = args["session_id"]
	}
	post := func(path string, payload any, approval string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(string(mustJSON(payload))))
		r.Header.Set("Authorization", "Bearer "+token)
		if approval != "" {
			r.Header.Set("X-Skiff-Approval", approval)
			r.Header.Set("X-Skiff-Item", item)
		}
		w := httptest.NewRecorder()
		f.a.toolTestHandler().ServeHTTP(w, r)
		return w
	}
	const path = "/internal/tools/use_action"
	if post(path, envelope, "").Code != 403 {
		t.Fatal("missing destination review")
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post("/internal/v1/approvals", req, "") }()
	reauditWait(t, f.a, "SELECT FROM session_messages WHERE session_id=$1 AND queue_input->>'approval_item'=$2", call.Session, item)
	var approval, task, activity string
	must(f.a.db.QueryRow(`SELECT (payload_json->'card')->>'approval_id',(payload_json->'card')->>'task_id',id FROM session_messages JOIN decisions USING(session_id,id) WHERE session_id=$1 AND queue_input->>'approval_item'=$2 AND (payload_json->'card')->>'action_label' LIKE '% → %' AND (payload_json->'card')::text NOT LIKE '%private-value%'`, call.Session, item).Scan(&approval, &task, &activity))
	answer := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "allow"}))))
	answer.SetPathValue("id", call.Session)
	answer.SetPathValue("approval", approval)
	f.a.answerApproval(httptest.NewRecorder(), answer.WithContext(context.WithValue(answer.Context(), contextKey{}, f.p)))
	if w := <-done; w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	changed := map[string]any{"action": "connectors.send", "input": map[string]any{"connector_id": id(), "text": "changed"}}
	if post(path, changed, approval).Code != 403 {
		t.Fatal("changed recipient approved")
	}
	if w := post(path, envelope, approval); w.Code != code {
		t.Fatal(w.Code, w.Body)
	}
	if post(path, envelope, approval).Code != 403 {
		t.Fatal("repeated external message")
	}
}

func TestWebhookSendApprovalAcrossQueue(t *testing.T) {
	for _, scenario := range []string{"deliver", "change", "restart-change", "restart-deliver", "legacy", "body", "method", "header", "secret", "callback", "invalid-proof"} {
		t.Run(scenario, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, a, key, user, bot := f.ctx, f.a, id(), f.p.UserID, f.bots[0]
			var sent atomic.Int32
			t.Setenv("CONNECTOR_ENCRYPTION_KEY", digest(id()))
			signingKey := id()
			const text = "已核对 <A&B>"
			sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent.Add(1)
				var payload map[string]string
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Header.Get("X-Signature") != "sha256="+webhookdriver.Hex(signingKey, body) || json.Unmarshal(body, &payload) != nil || r.URL.Path != "/approved" || r.Method != "POST" ||
					len(payload) != 5 || payload["event"] != "bot.send" || payload["text"] != text || payload["bot_id"] != bot || payload["connector_id"] != key || payload["occurred_at"] == "" {
					t.Error("wrong destination or internal approval data in public payload")
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer sink.Close()
			settings := connectorSettings{OutboundEnabled: true, TargetURL: sink.URL + "/approved", HTTPMethod: "POST", SigningHeader: "X-Signature", Events: []string{"bot.send"}}
			exec(ctx, a.db, `INSERT INTO connectors(user_id,id,bot_id,kind,name,enabled,config,secret_ciphertext) VALUES($1,$2,$3,'webhook','Events',true,$4,$5)`, user, key, bot, string(mustJSON(settings)), a.encrypt(string(mustJSON(connectorSecrets{SigningSecret: signingKey}))))
			f.approveConnectorSend(f.sender, map[string]any{"connector_id": key, "text": text}, 202)
			f.fact(`SELECT FROM connector_webhook_queue WHERE connector_id=$1 AND length(payload->>'_skiff_approval')=64 AND payload::text NOT LIKE '%/approved%'`, key)
			if strings.HasPrefix(scenario, "restart") {
				a = &app{db: f.a.db}
			}
			a.connectorHTTP = connectorHTTPOptions{webhookClient: sink.Client(), validateTarget: func(context.Context, string) error { return nil }}
			switch scenario {
			case "change", "restart-change":
				settings.TargetURL = sink.URL + "/unapproved"
			case "method":
				settings.HTTPMethod = "PUT"
			case "header":
				settings.SigningHeader = "X-Changed"
			case "secret", "callback":
				if scenario == "secret" {
					exec(ctx, a.db, "UPDATE connectors SET secret_ciphertext=$2 WHERE id=$1", key, a.encrypt(string(mustJSON(connectorSecrets{SigningSecret: id()}))))
				} else {
					exec(ctx, a.db, "UPDATE connectors SET callback_secret_ciphertext=$2 WHERE id=$1", key, a.encrypt(id()))
				}
			case "legacy":
				exec(ctx, a.db, `UPDATE connector_webhook_queue SET payload=payload-'_skiff_approval' WHERE connector_id=$1`, key)
			case "invalid-proof":
				exec(ctx, a.db, `UPDATE connector_webhook_queue SET payload=payload||jsonb_build_object('_skiff_approval',$2::text) WHERE connector_id=$1`, key, digest(id()))
			case "body":
				exec(ctx, a.db, `UPDATE connector_webhook_queue SET payload=payload||'{"text":"changed"}' WHERE connector_id=$1`, key)
			}
			exec(ctx, a.db, "UPDATE connectors SET config=$2 WHERE id=$1", key, string(mustJSON(settings)))
			if !a.workConnectorWebhook(ctx) || a.workConnectorWebhook(ctx) {
				t.Fatal("queue was not consumed exactly once")
			}
			if scenario == "deliver" || scenario == "restart-deliver" {
				if sent.Load() != 1 {
					t.Fatal("approved delivery missing")
				}
				f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM user_notifications WHERE resource_id=$1)`, key)
			} else {
				if sent.Load() != 0 {
					t.Fatal("unapproved delivery")
				}
				f.fact(`SELECT FROM user_notifications n JOIN event_outbox o ON o.resource_id=n.id WHERE n.resource_id=$1 AND n.status='pending'
					AND n.error_code='WEBHOOK_APPROVAL_REQUIRED' AND n.retry_action='' AND n.retry_payload='{}' AND o.type='notification.created'`, key)
			}
		})
	}
}

func TestLongConnectorApprovalShowsConversation(t *testing.T) {
	f := newCollaborationFixture(t)
	owner, bot, key := f.p.UserID, f.bots[0], id()
	title := "指定收件会话"
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, title)
	exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,id,bot_id,kind,name,app_id,enabled) VALUES($1,$2,$3,'feishu',$4,'fixture',true)`, owner, key, bot, strings.Repeat("长", 120))
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET connector_id=$2,connector_kind='feishu',external_chat_id='fixture' WHERE user_id=$1 AND bot_id=$3 AND id=$4`, owner, key, bot, target)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET im_chat_type='group',im_last_activity_at=now() WHERE id=$1", target)
	r := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(string(mustJSON(map[string]any{"operation": "tool", "target": "skiff", "action": "connectors.send", "args_digest": digest(id()), "item_digest": digest(id()), "connector_id": key, "session_id": target, "timeout_seconds": 1}))))
	r.Header.Set("Authorization", "Bearer "+f.sender)
	w := httptest.NewRecorder()
	f.a.toolTestHandler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	f.fact(`SELECT FROM decisions WHERE session_id=$1 AND (payload_json->'card')->>'action_label' LIKE $2 AND (payload_json->'card')->>'action_label_en' LIKE $2 AND (payload_json->'card')->>'description' LIKE $2`, f.origin, "%长 / "+title)
}

func TestConnectorToolsScopedToTurnAndMember(t *testing.T) {
	t.Setenv("FIXTURE_DEPLOY_TOKEN", "environment-credential")
	f := newCollaborationFixture(t)
	user, bot := f.p.UserID, f.bots[0]
	webhook, other, im := id(), id(), id()
	for _, r := range []struct{ id, bot string }{{webhook, bot}, {other, f.bots[1]}} {
		exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,id,bot_id,kind,name,enabled,config) VALUES($1,$2,$3,'webhook','Events',true,'{"outbound_enabled":true,"events":["bot.send"],"target_url":"https://example.org"}')`, user, r.id, r.bot)
	}
	exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,id,bot_id,kind,name,app_id,enabled) VALUES($1,$2,$3,'feishu','IM','provider-a',true)`, user, im, bot)
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, "Chat")
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET connector_id=$2,connector_kind='feishu',external_chat_id='group' WHERE user_id=$1 AND bot_id=$3 AND id=$4`, user, im, bot, target)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET im_chat_type='group',im_last_activity_at=now() WHERE id=$1", target)
	items := f.tool(f.sender, "list_connectors", nil, 200)["items"]
	b, _ := json.Marshal(items)
	if len(items.([]any)) != 2 || strings.Contains(string(b), other) || strings.Contains(string(b), "example.org") || !strings.Contains(string(b), target) {
		t.Fatal("connector discovery has wrong scope")
	}
	send := func(key, session string, code int) {
		i := map[string]any{"text": "通知 token=private-value environment-credential scheme://u:pass@host " + f.sender, "connector_id": key}
		if session != "" {
			i["session_id"] = session
		}
		f.tool(f.sender, "send_connector_message", i, 403)
		if code == 202 {
			f.approveConnectorSend(f.sender, i, code)
		}
	}
	send(other, "", 403)
	send(im, f.origin, 403)
	send(webhook, "", 202)
	var payload string
	must(f.a.db.QueryRow("SELECT payload FROM connector_webhook_queue WHERE connector_id=$1 AND event='bot.send'", webhook).Scan(&payload))
	if strings.Contains(payload, "private-value") || strings.Contains(payload, f.sender) || strings.Contains(payload, "environment-credential") || strings.Contains(payload, "u:pass") || !strings.Contains(payload, "通知") {
		t.Fatal("outbound text not redacted")
	}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET im_last_activity_at=now()-interval '12 hours' WHERE id=$1", target)
	send(im, target, 403)
	exec(f.ctx, f.a.db, "UPDATE connectors SET enabled=false WHERE id=$1", webhook)
	send(webhook, "", 403)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
	f.tool(f.sender, "list_connectors", nil, 403)
}
