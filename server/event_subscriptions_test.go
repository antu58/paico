package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestDeviceBusinessEventSubscriptionLifecycle(t *testing.T) {
	a := platformTestApp(t)
	configureTestCLI(a)
	p, ella := reauditOwner(t, a)
	ctx := context.Background()
	bot := id()
	exec(ctx, a.db, `INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename,chat_engine,chat_model) VALUES($1,$2,'普通派派','file','avatar.webp','claude','fixture/one')`, p.UserID, bot)
	a.ensureBotFiles(p.UserID, bot, "普通派派", "", "")
	call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return callPlatform(t, a, method, "/api/v1/bots/"+bot+"/event-subscriptions"+path, op, body, false, status)
	}
	if got := platformObject(t, call("GET", "", "listEventSubscriptions", "", 200)); len(got["subscriptions"].([]any)) != 0 || len(got["event_types"].([]any)) != 3 {
		t.Fatal(got)
	}
	if !exists(ctx, a.db, `SELECT 1 FROM bot_event_subscriptions WHERE user_id=$1 AND bot_id=$2 AND event_type='device.joined' AND filters='{"device_types":["desktop"]}'`, p.UserID, ella) {
		t.Fatal("missing secretary default")
	}
	for _, bad := range []string{`null`, `[]`, `{"unknown":[]}`, `{"device_types":["phone"]}`, `{"node_ids":["../bad"]}`, `{"node_ids":"desk"}`, `{"node_ids":[null]}`} {
		call("POST", "", "createEventSubscription", `{"event_type":"device.joined","filters":`+bad+`}`, 400)
	}
	call("POST", "", "createEventSubscription", `{"event_type":"bad"}`, 400)
	online := platformObject(t, call("POST", "", "createEventSubscription", `{"event_type":"device.online","filters":{"device_types":["desktop"],"node_ids":["event-desk"]},"instruction":"报告上线"}`, 201))["id"].(string)
	offline := platformObject(t, call("POST", "", "createEventSubscription", `{"event_type":"device.offline","filters":{"node_ids":["event-desk"]}}`, 201))["id"].(string)
	call("PATCH", "/"+offline, "updateEventSubscription", `{"enabled":false}`, 200)
	call("PATCH", "/"+offline, "updateEventSubscription", `{"enabled":true}`, 200)
	// A different ordinary member can mount the packaged onboarding skill.
	var skill string
	must(a.db.QueryRow("SELECT id FROM skills WHERE user_id=$1 AND name='device-onboarding' AND builtin_mountable", p.UserID).Scan(&skill))
	callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/skills", "mountSkill", `{"skill_id":"`+skill+`"}`, false, 204)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", p.UserID, bot, skill) {
		t.Fatal("ordinary Pai could not mount skill")
	}

	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	defer srv.Close()
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Available: true}}
	connect := func(node string) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
		must(err)
		must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: node, UserID: p.UserID, Name: "工作电脑", OSVersion: "macOS 15.2", AgentProbes: &probes, Engines: []string{"codex"}, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
		var frame protocol.Message
		must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
		must(ws.ReadJSON(&frame))
		if frame.Type != "registered" {
			t.Fatal(frame)
		}
		return ws
	}
	closeNode := func(ws *websocket.Conn) {
		ws.Close()
		reauditWait(t, a, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='event-desk' AND NOT online", p.UserID)
	}
	now := time.Now()
	drain := func(at time.Time) {
		for a.dispatchDomainEvent(ctx, at, 5*time.Minute) {
		}
	}
	count := func(member string) int {
		var n int
		must(a.db.QueryRow("SELECT count(*) FROM bot_sessions WHERE user_id=$1 AND bot_id=$2", p.UserID, member).Scan(&n))
		return n
	}
	ws := connect("event-desk")
	if !exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='event-desk' AND joined_notified_at IS NOT NULL", p.UserID) {
		t.Fatal("joined marker missing")
	}
	var joined DomainEvent
	must(a.db.QueryRowContext(ctx, "SELECT message_id,'urn:skiff:core',event_type,subject,created_at,user_id,payload FROM domain_event_outbox WHERE user_id=$1 AND event_type='device.joined'", p.UserID).Scan(&joined.MessageID, &joined.Source, &joined.Type, &joined.Subject, &joined.OccurredAt, &joined.UserID, &joined.Data))
	// An unacknowledged delivery rolls back both the queued conversation and
	// Inbox marker. Replaying the same ID after commit must not create either again.
	router := DomainEventRouter{a, 5 * time.Minute}
	interrupted, err := a.db.BeginTx(ctx, nil)
	must(err)
	router.Route(ctx, interrupted, joined, now)
	must(interrupted.Rollback())
	if count(ella) != 1 || exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE status='queued'") {
		t.Fatal("rolled-back delivery changed the initial welcome")
	}
	drain(now)
	tx(ctx, a.db, func(t *sql.Tx) { router.Route(ctx, t, joined, now) })
	if count(ella) != 1 || count(bot) != 1 {
		t.Fatalf("joined/online delivery counts %d %d", count(ella), count(bot))
	}
	// Join and online event payloads are normal queued conversations.
	var model string
	must(a.db.QueryRow("SELECT chat_model FROM bot_sessions WHERE user_id=$1 AND bot_id=$2", p.UserID, bot).Scan(&model))
	if model != "fixture/one" {
		t.Fatal("event did not use executing Pai default", model)
	}
	if !exists(ctx, a.db, `SELECT 1 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.bot_id=$1 AND m.content LIKE '%工作电脑%' AND m.content LIKE '%codex%' AND m.queue_input->'source'->>'root_origin'='business_event'`, ella) {
		t.Fatal("event payload or provenance missing")
	}
	// The real foreground dispatcher consumes events without forwarding them
	// as project tasks. Use its authoritative runtime callback grant.
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		must(json.NewDecoder(r.Body).Decode(&payload))
		if payload["root_origin"] != "business_event" || payload["workspace_write_mode"] != "none" || strings.Contains(payload["message"].(string), "此消息由本派派从另一会话转达") {
			t.Error("event grant or prompt incorrect", payload)
		}
		if strings.Contains(payload["message"].(string), "device.joined") && (!strings.Contains(payload["message"].(string), "首台桌面电脑") || !strings.Contains(payload["message"].(string), "我是艾拉")) {
			t.Errorf("missing context: welcome=%t first-desktop=%t", strings.Contains(payload["message"].(string), "我是艾拉"), strings.Contains(payload["message"].(string), "首台桌面电脑"))
		}
		token := payload["token"].(string)
		req := httptest.NewRequest("POST", "/internal/tools/create_event_subscription", bytes.NewReader([]byte(`{"event_type":"device.joined"}`)))
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		a.handler().ServeHTTP(out, req)
		if out.Code != 403 {
			t.Error("event turn modified subscription", out.Code)
		}
		jsonOut(w, 200, map[string]string{"text": "设备接入完成"})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	for range 2 {
		j := a.foregroundDispatcher().claim(ctx)
		if j == nil {
			t.Fatal("event not queued")
		}
		a.runBackgroundForeground(ctx, j)
		wantUnread := 1
		if j.bot == ella {
			wantUnread++
		}
		if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND has_unread AND unread_count=$2 AND status='idle'", j.session, wantUnread) {
			t.Fatal("event response not delivered")
		}
		if !exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE resource_type='session' AND resource_id=$1", j.session) {
			t.Fatal("missing session synchronization")
		}
		patch := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/sessions/"+j.session, "renameChatSession", `{"title":"主人手动标题"}`, false, 200))
		if patch["title_customized"] != true || patch["title"] != "主人手动标题" {
			t.Fatal("manual PATCH did not protect title", patch)
		}
	}
	closeNode(ws)
	drain(now.Add(time.Second))
	if count(bot) != 2 {
		t.Fatal("offline not delivered")
	}
	ws = connect("event-desk")
	drain(now.Add(2 * time.Second))
	closeNode(ws)
	drain(now.Add(3 * time.Second))
	if count(ella) != 1 || count(bot) != 2 {
		t.Fatal("reconnect repeated join or ignored cooldown")
	}
	ws = connect("event-desk")
	drain(now.Add(6 * time.Minute))
	if count(ella) != 1 || count(bot) != 3 {
		t.Fatal("online cooldown did not expire")
	}
	closeNode(ws)
	drain(now.Add(6*time.Minute + time.Second))
	call("DELETE", "/"+online, "deleteEventSubscription", "", 204)
	call("DELETE", "/"+offline, "deleteEventSubscription", "", 204)
	// Hard deletion + new record legitimately emits another joined event.
	exec(ctx, a.db, "DELETE FROM agent_nodes WHERE user_id=$1 AND id='event-desk'", p.UserID)
	ws = connect("event-desk")
	drain(now.Add(7 * time.Minute))
	if count(ella) != 2 || count(bot) != 4 {
		t.Fatalf("new registration or deletion filter failed %d %d", count(ella), count(bot))
	}
	closeNode(ws)
	var defaultID string
	must(a.db.QueryRow("SELECT id FROM bot_event_subscriptions WHERE user_id=$1 AND bot_id=$2", p.UserID, ella).Scan(&defaultID))
	callPlatform(t, a, "DELETE", "/api/v1/bots/"+ella+"/event-subscriptions/"+defaultID, "deleteEventSubscription", "", false, 204)
	a.refreshBuiltinSkills(ctx)
	a.initUser(ctx, p.Subject)
	ws = connect("event-desk")
	drain(now.Add(8 * time.Minute))
	if count(ella) != 2 || exists(ctx, a.db, "SELECT 1 FROM bot_event_subscriptions WHERE user_id=$1 AND bot_id=$2", p.UserID, ella) {
		t.Fatal("deleted default subscription was restored")
	}
	closeNode(ws)
}

func TestEventSubscriptionToolAuthorization(t *testing.T) {
	f := newCollaborationFixture(t)
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Other")
	turn := id()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", other, turn)
	otherToken := f.cap(f.p, f.bots[1], other, turn)
	s := f.tool(f.sender, "create_event_subscription", map[string]any{"event_type": "device.online"}, 201)
	key := s["id"].(string)
	f.tool(otherToken, "update_event_subscription", map[string]any{"subscription_id": key, "enabled": false}, 404)
	f.tool(otherToken, "delete_event_subscription", map[string]any{"subscription_id": key}, 404)
	for _, origin := range []string{originIM, originWebhook, originSchedule, originMemory, originBusinessEvent} {
		token := f.cap(f.p, f.bots[0], f.origin, f.turn)
		f.a.callsMu.Lock()
		c := f.a.calls[token]
		c.RootOrigin = origin
		c.WorkspaceWriteMode = "direct"
		f.a.calls[token] = c
		f.a.callsMu.Unlock()
		f.tool(token, "create_event_subscription", map[string]any{"event_type": "device.joined"}, 403)
	}
	f.tool(f.sender, "update_event_subscription", map[string]any{"subscription_id": key, "enabled": false}, 200)
	f.tool(f.sender, "delete_event_subscription", map[string]any{"subscription_id": key}, 200)
}

func TestMemoryUpkeepSourceModelAndTitleFence(t *testing.T) {
	f, _, _ := personalFixture(t)
	ctx, a, user, bot := f.ctx, f.a, f.p.UserID, f.bots[0]
	second := a.createChatSession(ctx, a.db, f.p, bot, "你好")
	unrelated := a.createChatSession(ctx, a.db, f.p, bot, "Other")
	exec(ctx, a.db, "UPDATE bots SET chat_engine='claude',chat_model='fixture/one' WHERE user_id=$1 AND id=$2", user, bot)
	exec(ctx, a.db, "UPDATE bot_sessions SET title='你好',chat_model='fixture/one' WHERE id=$1", f.origin)
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_model='fixture/two' WHERE id=$1", second)
	c := memoryUpkeepConfig()
	points := []memorySavePoint{{SessionID: f.origin, TurnID: f.turn, Note: "偏好一", OwnerExcerpt: "偏好一"}, {SessionID: second, TurnID: id(), Note: "偏好二", OwnerExcerpt: "偏好二"}}
	attempt, claim := a.claimMemoryUpkeep(ctx, c, user, bot, points)
	if claim != upkeepClaimed || attempt.target.Model != "fixture/two" || !attempt.call.MemoryTitleSessions[f.origin] || !attempt.call.MemoryTitleSessions[second] || attempt.call.MemoryTitleSessions[unrelated] {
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
	f.tool(f.sender, "rename_session", map[string]any{"title": "永久手动标题"}, 200)
	f.tool(token, "update_session_title", map[string]any{"session_id": f.origin, "title": "自动覆盖"}, 403)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND title='永久手动标题' AND title_customized", f.origin)
	// Nightly chooses the latest owner message, not a later assistant reply
	// associated with an older owner turn in a different session.
	exec(ctx, a.db, "DELETE FROM bot_memory_upkeep_leases")
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE user_id=$1", user)
	now := time.Now().Add(-time.Hour)
	first, latest := id(), id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,created_at,queue_input) VALUES($1,$2,'user','old','sent',$3,'{"owner_workbench":true}'),($4,$5,'user','latest','sent',$6,'{"owner_workbench":true}')`, first, f.origin, now, latest, second, now.Add(time.Minute))
	// The fixture's original owner message has a newer timestamp; exclude it.
	exec(ctx, a.db, "DELETE FROM session_messages WHERE session_id=$1 AND id<>$2", f.origin, first)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,created_at,reply_to_message_id) VALUES($1,$2,'assistant','late assistant','sent',$3,$4)`, id(), f.origin, now.Add(2*time.Minute), first)
	attempt, claim = a.claimMemoryUpkeep(ctx, c, user, bot, nil)
	if claim != upkeepClaimed || attempt.target.Model != "fixture/two" || attempt.call.MemoryTitleSessions[f.origin] || !attempt.call.MemoryTitleSessions[second] {
		t.Fatal("nightly source model or title fence", claim, attempt.target)
	}
	target, err := a.resolveBackgroundChatTarget(ctx, a.db, user, bot, id())
	if err != nil || target.Model != "fixture/one" {
		t.Fatal("missing source did not fall back to bot", target, err)
	}
	exec(ctx, a.db, "UPDATE bots SET chat_model='' WHERE user_id=$1 AND id=$2", user, bot)
	a.chatDefaults = platformChatDefaults{Engine: "claude", Model: "fixture/two"}
	target, err = a.resolveBackgroundChatTarget(ctx, a.db, user, bot, id())
	if err != nil || target.Model != "fixture/two" {
		t.Fatal("missing member target did not fall back to platform", target, err)
	}
}

func TestScheduleBindsOriginAndDefersBusySession(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, user, bot := f.a, f.ctx, f.p.UserID, f.bots[0]
	d := a.scheduler()
	now := time.Now()
	d.now = func() time.Time { return now }
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_model='fixture/one' WHERE id=$1", f.origin)
	data := map[string]any{"schedule_kind": "interval", "interval_seconds": 43200, "content": "fixture"}
	s := f.tool(f.sender, "create_schedule", data, 201)
	key := s["id"].(string)
	if s["session_id"] != f.origin {
		t.Fatal("same Pai schedule not bound", s)
	}
	data["executor_bot_id"] = f.bots[1]
	cross := f.tool(f.sender, "create_schedule", data, 201)
	if cross["session_id"] != nil {
		t.Fatal("cross Pai schedule bound to origin")
	}
	tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, user); a.requestScheduleRun(ctx, t, user, key, false) })
	candidate := scheduleCandidate{UserID: user, ID: key}
	if d.claim(ctx, candidate, true) != nil {
		t.Fatal("busy session occupied scheduler slot")
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	j := d.claim(ctx, candidate, true)
	if j == nil {
		t.Fatal("idle session not claimed")
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, id())
	d.runJob(ctx, *j)
	f.fact("SELECT 1 FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2", user, key)
	f.fact("SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2 AND running_at IS NULL AND consecutive_failures=0", user, key)
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	now = now.Add(3 * time.Second)
	j = d.claim(ctx, candidate, true)
	if j == nil {
		t.Fatal("deferred schedule not retried")
	}
	var gotSession, gotModel string
	d.execute = func(_ context.Context, _ scheduledTask, _ actor, session, turn, msg, name, persona string, target cloudChatTarget, external string) (chatModelReply, error) {
		gotSession, gotModel = session, target.Model
		return chatModelReply{Text: "完成"}, nil
	}
	d.runJob(ctx, *j)
	if gotSession != f.origin || gotModel != "fixture/one" {
		t.Fatal("schedule lost original state/model", gotSession, gotModel)
	}
	f.fact("SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2 AND last_run_status='succeeded' AND session_id=$3", user, key, f.origin)
	exec(ctx, a.db, "DELETE FROM bot_sessions WHERE id=$1", f.origin)
	exec(ctx, a.db, "UPDATE bots SET chat_engine='claude',chat_model='fixture/two' WHERE user_id=$1 AND id=$2", user, bot)
	tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, user); a.requestScheduleRun(ctx, t, user, key, false) })
	j = d.claim(ctx, candidate, true)
	if j == nil {
		t.Fatal("deleted source not claimable")
	}
	d.runJob(ctx, *j)
	if gotSession == f.origin || gotModel != "fixture/two" {
		t.Fatal("deleted source did not recreate using Pai default", gotSession, gotModel)
	}
	f.fact("SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2 AND session_id=$3 AND last_run_status='succeeded'", user, key, gotSession)

}
