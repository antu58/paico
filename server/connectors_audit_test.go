package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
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
		f.a.handler().ServeHTTP(w, r)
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
	must(f.a.db.QueryRow(`SELECT question_card->>'approval_id',question_card->>'task_id',id FROM session_messages WHERE session_id=$1 AND queue_input->>'approval_item'=$2 AND question_card->>'action_label' LIKE '% → %' AND question_card::text NOT LIKE '%private-value%'`, call.Session, item).Scan(&approval, &task, &activity))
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
	exec(f.ctx, f.a.db, `INSERT INTO connector_conversations(user_id,connector_id,bot_id,session_id,external_chat_id,chat_type) VALUES($1,$2,$3,$4,'group','group')`, user, im, bot, target)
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
	exec(f.ctx, f.a.db, "UPDATE connector_conversations SET last_activity_at=now()-interval '12 hours' WHERE session_id=$1", target)
	send(im, target, 403)
	exec(f.ctx, f.a.db, "UPDATE connectors SET enabled=false WHERE id=$1", webhook)
	send(webhook, "", 403)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
	f.tool(f.sender, "list_connectors", nil, 403)
}
