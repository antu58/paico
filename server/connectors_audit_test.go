package main

import (
	"encoding/json"
	"strings"
	"testing"
)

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
		f.tool(f.sender, "send_connector_message", i, code)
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
