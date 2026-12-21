package main

import (
	"strings"
	"testing"
	"time"
)

func TestMemoryUpkeepSourceModelAndTitleFence(t *testing.T) {
	f, _, _ := personalFixture(t)
	ctx, a, user, bot := f.ctx, f.a, f.p.UserID, f.bots[0]
	second := a.createChatSession(ctx, a.db, f.p, bot, "你好")
	unrelated := a.createChatSession(ctx, a.db, f.p, bot, "Other")
	a.loadCloudPolicy(ctx)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, providerPool)
	exec(ctx, a.db, "UPDATE bots SET chat_engine='oauth_google',chat_model='fixture/one' WHERE user_id=$1 AND id=$2", user, bot)
	exec(ctx, a.db, "UPDATE bot_sessions SET title='你好',chat_model='fixture/one' WHERE id=$1", f.origin)
	exec(ctx, a.db, `UPDATE bot_sessions SET chat_override='{"account_id":"oauth_google","model":"fixture/two"}' WHERE id=$1`, second)
	c := memoryUpkeepConfig()
	points := []memorySavePoint{{SessionID: f.origin, TurnID: f.turn, Note: "偏好一", OwnerExcerpt: "偏好一"}, {SessionID: second, TurnID: id(), Note: "偏好二", OwnerExcerpt: "偏好二"}}
	attempt, claim := a.claimMemoryUpkeep(ctx, c, user, bot, points)
	if claim != upkeepClaimed || attempt.target.Model != "fixture/one" || !attempt.call.MemoryTitleSessions[f.origin] || !attempt.call.MemoryTitleSessions[second] || attempt.call.MemoryTitleSessions[unrelated] {
		t.Fatal("daylight source model or title capability", claim, attempt.target)
	}
	token := attempt.payload["token"].(string)
	a.callsMu.Lock()
	a.calls[token] = attempt.call
	a.callsMu.Unlock()
	f.tool(token, "update_session_title", map[string]any{"session_id": second, "title": "长期偏好整理"}, 200)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND title='长期偏好整理' AND NOT title_customized", second)
	f.tool(token, "update_session_title", map[string]any{"session_id": unrelated, "title": "越权"}, 403)
	f.tool(token, "update_session_title", map[string]any{"session_id": second, "title": strings.Repeat("字", 61)}, 400)
	exec(ctx, a.db, "UPDATE bot_sessions SET title='永久手动标题',title_customized=true WHERE id=$1", f.origin)
	f.tool(token, "update_session_title", map[string]any{"session_id": f.origin, "title": "自动覆盖"}, 403)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND title='永久手动标题' AND title_customized", f.origin)
	// The Pai controls the model. Nightly chooses the latest owner message, not a later assistant reply
	// associated with an older owner turn in a different session.
	exec(ctx, a.db, "UPDATE memory_upkeep_state SET turn_id=NULL,expires_at=NULL")
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE user_id=$1", user)
	now := time.Now().Add(-time.Hour)
	first, latest := id(), id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,created_at,queue_input) VALUES($1,$2,'user','old','sent',$3,'{"owner_workbench":true}'),($4,$5,'user','latest','sent',$6,'{"owner_workbench":true}')`, first, f.origin, now, latest, second, now.Add(time.Minute))
	// The fixture's original owner message has a newer timestamp; exclude it.
	exec(ctx, a.db, "DELETE FROM session_messages WHERE session_id=$1 AND id<>$2", f.origin, first)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,created_at,reply_to_message_id) VALUES($1,$2,'assistant','late assistant','sent',$3,$4)`, id(), f.origin, now.Add(2*time.Minute), first)
	attempt, claim = a.claimMemoryUpkeep(ctx, c, user, bot, nil)
	if claim != upkeepClaimed || attempt.target.Model != "fixture/one" || attempt.call.MemoryTitleSessions[f.origin] || !attempt.call.MemoryTitleSessions[second] {
		t.Fatal("nightly source model or title fence", claim, attempt.target)
	}
	target, err := a.resolveBackgroundChatTarget(ctx, a.db, user, bot, id())
	if err != nil || target.Model != "fixture/one" {
		t.Fatal("missing source did not fall back to bot", target, err)
	}
	exec(ctx, a.db, "UPDATE bots SET chat_engine='',chat_model='' WHERE user_id=$1 AND id=$2", user, bot)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"shared":{"chat_selection":{"account_id":"oauth_google","model":"fixture/two"}}}' WHERE id=$1`, user)
	target, err = a.resolveBackgroundChatTarget(ctx, a.db, user, bot, id())
	if err != nil || target.Model != "fixture/two" {
		t.Fatal("missing member target did not fall back to account", target, err)
	}
}
