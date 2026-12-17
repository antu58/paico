package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func TestSessionEngineSwitchHandoff(t *testing.T) {
	ctx := context.Background()
	a := platformTestApp(t)
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 64))
	configureTestCLI(a)
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	a.cloudAgents = cloudAgentSnapshot{reachable: true, scannedAt: time.Now(), checkedAt: time.Now(), enabled: map[string]bool{"agy": true, "codex": true}, probes: map[string]protocol.AgentProbeStatus{}}
	for _, engine := range []string{"agy", "codex"} {
		a.cloudAgents.probes[engine] = protocol.AgentProbeStatus{Found: true, Available: true, DefaultModel: "alpha", DefaultThinking: "high", Models: []protocol.AgentModelCapability{
			{ID: "alpha", SupportedThinkingLevels: []string{"high"}, DefaultThinking: "high"},
			{ID: "beta", SupportedThinkingLevels: []string{"low"}, DefaultThinking: "low"},
		}}
	}
	a.cloudAgents.probes["claude"] = testCLIProbe()
	newSession := func() string { return a.createChatSession(ctx, a.db, p, bot, "history fixture") }
	f := foregroundTestAPI{t: t, a: a, p: p, bot: bot, session: newSession()}
	patch := func(engine, model, thinking string) {
		t.Helper()
		body := map[string]string{"engine": engine, "model": model, "thinking": thinking}
		callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-chat-defaults", "", string(mustJSON(body)), true, 200)
	}
	assertSession := func(session, engine, model, thought, external string, gen int, pending bool) {
		t.Helper()
		if !exists(ctx, a.db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine=$2 AND chat_model=$3 AND chat_thinking=$4
			AND external_session_id=$5 AND engine_generation=$6 AND (engine_handoff IS NOT NULL)=$7`, session, engine, model, thought, external, gen, pending) {
			t.Fatalf("unexpected state: %s", one(ctx, a.db, "SELECT * FROM bot_sessions WHERE id=$1", session))
		}
	}
	countDivider := func(session string) int {
		var n int
		must(a.db.QueryRow("SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='system'", session).Scan(&n))
		return n
	}
	type request struct{ Path, Engine, Model, Thinking, Ref, Key, Prompt, Turn string }
	calls := make(chan request, 64)
	var fail atomic.Bool
	var hold sync.Mutex
	gates := map[string]chan struct{}{}
	releaseAll := func() {
		hold.Lock()
		defer hold.Unlock()
		for k, g := range gates {
			close(g)
			delete(gates, k)
		}
	}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		must(json.NewDecoder(r.Body).Decode(&m))
		str := func(k string) string { v, _ := m[k].(string); return v }
		in := request{r.URL.Path, str("engine"), str("model"), str("thinking"), str("external_session_id"), str("session_key"), str("message"), str("turn_id")}
		calls <- in
		if r.URL.Path == "/chat/abort" {
			jsonOut(w, 200, map[string]bool{"ok": true})
			return
		}
		hold.Lock()
		var gate chan struct{}
		for ending, g := range gates {
			if strings.HasSuffix(in.Prompt, ending) {
				gate = g
				break
			}
		}
		hold.Unlock()
		if gate != nil {
			<-gate
		}
		if fail.Load() {
			jsonOut(w, 503, map[string]string{"error": "fixture failure"})
			return
		}
		text := "reply " + in.Engine
		if strings.HasSuffix(in.Prompt, "old in flight") {
			text = "old in-flight reply"
		}
		jsonOut(w, 200, map[string]string{"text": text, "external_session_id": in.Engine + "-native-" + in.Turn[:8]})
	}))
	defer runtime.Close()
	defer releaseAll()
	a.runtimeURL = runtime.URL
	next := func(engine string) request {
		t.Helper()
		select {
		case req := <-calls:
			if req.Engine != engine {
				t.Fatalf("wrong runtime engine: %+v", req)
			}
			return req
		case <-time.After(8 * time.Second):
			t.Fatal("missing model invocation")
		}
		return request{}
	}
	assertLazy := func() {
		t.Helper()
		select {
		case req := <-calls:
			t.Fatalf("switch unexpectedly called runtime %+v", req)
		default:
		}
	}
	assertContext := func(req request, latest string, contains ...string) {
		t.Helper()
		if !strings.HasPrefix(req.Prompt, handoffStart) || !strings.HasSuffix(req.Prompt, handoffEnd+latest) || strings.Count(req.Prompt, handoffStart) != 1 {
			t.Fatalf("missing handoff boundary: %q", req.Prompt)
		}
		for _, s := range contains {
			if !strings.Contains(req.Prompt, s) {
				t.Fatalf("missing context %q in %q", s, req.Prompt)
			}
		}
		for _, s := range []string{"sk-privatehistory123", "已从 Claude 切换为 Agy", "failed historical message", "queued future message"} {
			if strings.Contains(req.Prompt, s) {
				t.Fatalf("invalid handoff context: %q", req.Prompt)
			}
		}
	}

	other := newSession()
	empty := newSession()
	f.send("real user history sk-privatehistory123", "queue", nil, 200)
	claude := next("claude")
	if claude.Key != chatRuntimeKey(p, f.session, 0) {
		t.Fatal(claude)
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,queue_input) VALUES($1,$3,'user','failed historical message','failed','{}'),($2,$3,'user','queued future message','queued','{"canceling":true}')`, id(), id(), f.session)
	before := one(ctx, a.db, "SELECT unread_count,has_unread,last_message_preview,last_message_at FROM bot_sessions WHERE id=$1", f.session)
	patch("agy", "alpha", "high")
	after := one(ctx, a.db, "SELECT unread_count,has_unread,last_message_preview,last_message_at FROM bot_sessions WHERE id=$1", f.session)
	if string(before) != string(after) {
		t.Fatal("admin write changed session view")
	}
	assertSession(f.session, "claude", "fixture/two", "off", "claude-native-"+claude.Turn[:8], 0, false)
	assertSession(other, "claude", "", "", "", 0, false)
	assertLazy()
	// A genuinely empty conversation is switched without history or a divider.
	emptyAPI := foregroundTestAPI{t, a, p, bot, empty}
	emptyAPI.send("first empty turn", "queue", nil, 200)
	req := next("agy")
	if req.Prompt != "first empty turn" || req.Ref != "" || req.Key != chatRuntimeKey(p, empty, 0) {
		t.Fatal(req)
	}
	if countDivider(empty) != 0 {
		t.Fatal("empty session has divider")
	}

	// Failed handoff stays pending; retry after another platform switch
	// starts a new generation and carries the same completed history.
	fail.Store(true)
	retry := f.send("first new turn", "queue", nil, 503)
	req = next("agy")
	assertContext(req, "first new turn", "real user history", "reply claude", "[redacted]")
	if req.Ref != "" || req.Key != chatRuntimeKey(p, f.session, 1) {
		t.Fatal(req)
	}
	assertSession(f.session, "agy", "alpha", "high", "", 1, true)
	if countDivider(f.session) != 0 || !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND engine_handoff->>'divider_message_id'=''", f.session) {
		t.Fatal("handoff must be silent")
	}
	patch("codex", "alpha", "high")
	fail.Store(false)
	f.call(a.retryChatSession, "POST", f.session, string(mustJSON(map[string]any{"message_id": retry["message_id"]})), "", 200)
	req = next("codex")
	assertContext(req, "first new turn", "reply claude")
	ref := "codex-native-" + req.Turn[:8]
	assertSession(f.session, "codex", "alpha", "high", ref, 2, false)
	patch("codex", "beta", "low")
	assertSession(f.session, "codex", "alpha", "high", ref, 2, false)
	f.send("second new turn", "queue", nil, 200)
	req = next("codex")
	if req.Prompt != "second new turn" || req.Ref != ref || req.Model != "beta" || req.Thinking != "low" {
		t.Fatal(req)
	}
	ref = "codex-native-" + req.Turn[:8]
	assertSession(f.session, "codex", "beta", "low", ref, 2, false)

	// Admin updates never interrupt a running turn. The FIFO successor
	// sees the old completed reply, even if it was enqueued before the reply.
	hold.Lock()
	gates["old in flight"] = make(chan struct{})
	hold.Unlock()
	done := f.asyncSend("old in flight")
	old := next("codex")
	sendKeyed := func(key, message, delivery string, want int) any {
		body := map[string]string{"message": message, "session_id": f.session, "client_message_id": key}
		if delivery != "" {
			body["delivery"] = delivery
		}
		return f.call(a.plainChat, "POST", bot, string(mustJSON(body)), "", want)["message_id"]
	}
	key := id()
	queued := sendKeyed(key, "queued next turn", "", 202).(string)
	second := sendKeyed(id(), "queued second turn", "queue", 202).(string)
	if sendKeyed(key, "queued next turn", "queue", 202) != queued {
		t.Fatal("keyed replay changed id")
	}
	sendKeyed(key, "conflicting intent", "queue", 409)
	if !exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE id=$1 AND status='queued' AND turn_id IS NULL", second) {
		t.Fatal("not queued")
	}
	exec(ctx, a.db, "DELETE FROM session_messages WHERE session_id=$1 AND content='queued future message'", f.session)
	patch("agy", "alpha", "high")
	assertSession(f.session, "codex", "beta", "low", ref, 2, false)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND active_turn_engine='codex' AND active_turn_generation=2", f.session, old.Turn) {
		t.Fatal("switch interrupted turn")
	}
	assertLazy()
	releaseAll()
	assertAsyncCode(t, done, 200)
	assertSession(f.session, "codex", "beta", "low", "codex-native-"+old.Turn[:8], 2, false)
	stopQueue := runForegroundTestQueue(a)
	defer stopQueue()
	req = next("agy")
	assertContext(req, "queued next turn", "old in flight", "old in-flight reply")
	if req.Ref != "" || req.Key != chatRuntimeKey(p, f.session, 3) {
		t.Fatal(req)
	}
	f.waitReply(queued, "reply agy")
	req = next("agy")
	if req.Prompt != "queued second turn" || req.Ref == "" {
		t.Fatal(req)
	}
	f.waitReply(second, "reply agy")
	ref = "agy-native-" + req.Turn[:8]
	assertSession(f.session, "agy", "alpha", "high", ref, 3, false)
	patch("claude", "fixture/one", "off")
	f.send("back to Claude", "queue", nil, 200)
	req = next("claude")
	assertContext(req, "back to Claude", "reply agy", "old in-flight reply")
	if req.Key == claude.Key || req.Key != chatRuntimeKey(p, f.session, 4) {
		t.Fatal("stale Claude transcript", req)
	}
	assertSession(f.session, "claude", "fixture/one", "off", "claude-native-"+req.Turn[:8], 4, false)
	f.send("Claude resumed", "queue", nil, 200)
	req = next("claude")
	if req.Prompt != "Claude resumed" || req.Key != chatRuntimeKey(p, f.session, 4) {
		t.Fatal(req)
	}

	patch("agy", "alpha", "high")
	hold.Lock()
	gates["stop first"] = make(chan struct{})
	hold.Unlock()
	done = f.asyncSend("stop first")
	req = next("agy")
	f.call(a.stopChatSession, "POST", f.session, "{}", "", 200)
	select {
	case abort := <-calls:
		if abort.Path != "/chat/abort" || abort.Turn != req.Turn || abort.Key != req.Key {
			t.Fatal(abort)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing abort")
	}
	releaseAll()
	assertAsyncCode(t, done, 409)
	assertSession(f.session, "agy", "alpha", "high", "", 5, true)
	f.send("after stop", "queue", nil, 200)
	req = next("agy")
	assertContext(req, "after stop", "Claude resumed")
	assertSession(f.session, "agy", "alpha", "high", "agy-native-"+req.Turn[:8], 5, false)
	if countDivider(f.session) != 0 {
		t.Fatal("visible engine switch inserted")
	}

	foreignBot := id()
	exec(ctx, a.db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'other','file','avatar.webp')", user, foreignBot)
	a.ensureBotFiles(user, foreignBot, "other", "", "")

	// Every generation belongs to the same logical session and is removed.
	for g := 0; g <= 5; g++ {
		dir := a.chatRuntimePath(p, bot, f.session, g)
		must(os.MkdirAll(dir, 0700))
		must(os.WriteFile(filepath.Join(dir, "history"), []byte("fixture"), 0600))
	}
	f.call(a.deleteChatSession, "DELETE", f.session, "", "", 204)
	for g := 0; g <= 5; g++ {
		if _, err := os.Stat(a.chatRuntimePath(p, bot, f.session, g)); !os.IsNotExist(err) {
			t.Fatalf("generation %d not removed: %v", g, err)
		}
	}
	assertSession(other, "claude", "", "", "", 0, false)

	// Every model ingress shares the durable one-shot handoff, including
	// background paths that persist outcomes in their own transactions.
	verifyBackground := func(req request, session, path, oldText string, gen int) {
		t.Helper()
		if strings.Contains(req.Prompt, privateHome) || strings.Contains(req.Prompt, privateQuote) || req.Path != path || !strings.HasPrefix(req.Prompt, handoffStart) || !strings.Contains(req.Prompt, oldText) || req.Ref != "" || req.Key != chatRuntimeKey(p, session, gen) {
			t.Fatalf("background handoff missing: %+v", req)
		}
		if countDivider(session) != 0 || !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND engine_handoff IS NULL AND active_turn_id IS NULL", session) {
			t.Fatal("background handoff not consumed")
		}
	}
	// No Pai-specific override: background sessions inherit the platform selection.
	exec(ctx, a.db, "UPDATE bots SET chat_engine='',chat_model='',chat_thinking='' WHERE id=$1", bot)
	var scheduleInput input
	must(json.Unmarshal([]byte(`{"schedule_kind":"interval","interval_seconds":43200,"content":"scheduled switch fixture"}`), &scheduleInput))
	schedule := a.createSchedule(ctx, p, bot, scheduleInput)
	scheduler := a.scheduler()
	scheduleRun := func() {
		t.Helper()
		callPlatform(t, a, "POST", "/api/v1/schedules/"+schedule.ID+"/run", "runSchedule", "", false, 202)
		job := scheduler.claim(ctx, scheduleCandidate{UserID: user, ID: schedule.ID}, true)
		if job == nil {
			t.Fatal("schedule not claimed")
		}
		scheduler.runJob(ctx, *job)
		schedule = scheduleFor(ctx, a.db, user, schedule.ID)
		if schedule.LastRunStatus != "succeeded" {
			t.Fatal(schedule)
		}
	}
	scheduleRun()
	firstSchedule := next("agy")
	patch("codex", "alpha", "high")
	scheduleRun()
	if req := next("agy"); req.Path != "/scheduled-chat" || req.Key != firstSchedule.Key || req.Ref == "" || strings.Contains(req.Prompt, handoffStart) {
		t.Fatal("bound schedule lost its conversation model/history", req)
	}
	scheduleRun()
	if req := next("agy"); req.Key != firstSchedule.Key || req.Ref == "" || strings.Contains(req.Prompt, handoffStart) {
		t.Fatal(req)
	}

	im := imFixture{a: a, p: p, bot: bot, ctx: ctx, t: t}
	event := im.external("feishu", "p2p")
	_, imSession := im.submit(event, "earlier IM history")
	if !a.imDispatcher().workModel(ctx) {
		t.Fatal("IM not claimed")
	}
	next("codex")
	// A legacy owner turn in the same transcript must not be forwarded
	// with the previous messages from this external audience.
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), imSession, privateHome)
	patch("agy", "alpha", "high")
	im.submit(event, "IM handoff input")
	if !a.imDispatcher().workModel(ctx) {
		t.Fatal("IM not claimed")
	}
	verifyBackground(next("agy"), imSession, "/scheduled-chat", "earlier IM history", 1)
	im.submit(event, "IM continuation")
	if !a.imDispatcher().workModel(ctx) {
		t.Fatal("IM not claimed")
	}
	if req := next("agy"); strings.Contains(req.Prompt, handoffStart) || req.Ref == "" {
		t.Fatal(req)
	}

	exec(ctx, a.db, "UPDATE bot_sessions SET external_session_id='old-owner-ref',external_session_audience='' WHERE id=$1", imSession)
	im.submit(event, "IM after legacy owner turn")
	if !a.imDispatcher().workModel(ctx) {
		t.Fatal("IM not claimed")
	}
	if req := next("agy"); req.Ref != "" || strings.Contains(req.Prompt, privateHome) {
		t.Fatal("reused legacy native history", req)
	}

	var hook protocol.BotWebhookCredential
	must(json.Unmarshal(callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/webhooks", "createBotWebhook", `{"name":"switch fixture"}`, false, 201).Body.Bytes(), &hook))
	hookRun := func() protocol.BotWebhookAccepted {
		t.Helper()
		var accepted protocol.BotWebhookAccepted
		must(json.Unmarshal(callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/webhooks/"+hook.Webhook.ID+"/test", "testBotWebhook", "", false, 202).Body.Bytes(), &accepted))
		if !a.webhookDispatcher().work(ctx) {
			t.Fatal("webhook not claimed")
		}
		return accepted
	}
	firstHook := hookRun()
	next("agy")
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), firstHook.SessionID, privateQuote)
	patch("codex", "alpha", "high")
	if hookRun().SessionID != firstHook.SessionID {
		t.Fatal("webhook session replaced")
	}
	verifyBackground(next("codex"), firstHook.SessionID, "/scheduled-chat", "reply agy", 1)
	hookRun()
	if req := next("codex"); strings.Contains(req.Prompt, handoffStart) || req.Ref == "" {
		t.Fatal(req)
	}

	receiptSession := newSession()
	originMessage := id()
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','earlier worker request')", originMessage, receiptSession)
	targetSession := a.createChatSession(ctx, a.db, p, foreignBot, "active collaboration")
	collaboration := id()
	exec(ctx, a.db, `INSERT INTO bot_collaborations(user_id,id,kind,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,root_id,depth,status,title,request_body)
		VALUES($1,$2,'ask',$3,$4,$5,$6,$7,$2,1,'running','fixture collaboration','ongoing work')`, user, collaboration, bot, receiptSession, originMessage, foreignBot, targetSession)
	worker := id()
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,session_id,status,root_origin)
		VALUES($1,$2,$3,$4,'cloud','claude','fixture task',$5,'running','owner_workbench')`, user, worker, bot, p.Subject, receiptSession)
	patch("agy", "alpha", "high")
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND session_id=$2 AND status='running' AND engine='claude'", worker, receiptSession) {
		t.Fatal("switch changed worker")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_collaborations WHERE id=$1 AND origin_session_id=$2 AND target_session_id=$3 AND status='running'", collaboration, receiptSession, targetSession) {
		t.Fatal("switch changed collaboration")
	}
	exec(ctx, a.db, "UPDATE workers SET status='succeeded',log_summary='worker done' WHERE id=$1", worker)
	drainDomainEvents(ctx, a)
	collab := a.collaborationDispatcher()
	job := collab.claim(ctx)
	if job == nil || job.Session != receiptSession {
		t.Fatal(job)
	}
	collab.runJob(ctx, job)
	verifyBackground(next("agy"), receiptSession, "/collaboration-chat", "earlier worker request", 1)
}

func TestSessionHandoffHistoryBudget(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner"}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	session := a.createChatSession(ctx, a.db, p, bot, "context budget")
	turn := id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", session, turn)
	for i := 0; i < 205; i++ {
		exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content,created_at) VALUES($1,$2,'assistant',$3,clock_timestamp())", id(), session, fmt.Sprintf("history-%03d", i))
	}
	call := callContext{Actor: p, Bot: bot, Session: session, Turn: turn, SourceMessageID: id()}
	actual := a.handoffPrompt(ctx, call, "current", "", true)
	if strings.Count(actual, "assistant:") != 200 || strings.Contains(actual, "history-004") || !strings.Contains(actual, "history-005") ||
		!strings.Contains(actual, "history-204") || !strings.Contains(actual, handoffTruncated) || strings.Index(actual, "history-005") >= strings.Index(actual, "history-204") {
		t.Fatal("count or chronology limit violated")
	}
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content,created_at) VALUES($1,$2,'assistant',$3,clock_timestamp())", id(), session, strings.Repeat("中文😀", 20000)+"newest-tail")
	actual = a.handoffPrompt(ctx, call, "current", "", true)
	if !utf8.ValidString(actual) || len(actual)-len("current") > handoffMaxBytes || !strings.Contains(actual, "newest-tail") || !strings.Contains(actual, handoffTruncated) {
		t.Fatal("UTF-8 byte limit violated", len(actual))
	}
}
