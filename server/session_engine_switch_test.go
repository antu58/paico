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
)

func TestSessionEngineSwitchHandoff(t *testing.T) {
	ctx := context.Background()
	a := platformTestApp(t)
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 64))
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	patch := switchProviderFixture(t, a)
	newSession := func() string { return a.createChatSession(ctx, a.db, p, bot, "history fixture") }
	f := foregroundTestAPI{t: t, a: a, p: p, bot: bot, session: newSession()}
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
		engine := str("engine")
		if engine == "pi" {
			engine = str("account_id")
		} else if engine == "agy" {
			engine = googleID
		}
		in := request{r.URL.Path, engine, str("model"), str("thinking"), str("external_session_id"), str("session_key"), str("message"), str("turn_id")}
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
		reply := map[string]string{"text": text, "external_session_id": in.Engine + "-native-" + in.Turn[:8]}
		if sync, ok := m["memory_sync"].(map[string]any); ok {
			reply["memory_ack"] = sync["current"].(string)
			if (in.Prompt == "second new turn" || strings.HasSuffix(in.Prompt, "first new turn")) && (m["memory"] == nil || sync["seen"] != nil) {
				t.Error("engine/model switch reused a warm memory cursor")
			}
		}
		jsonOut(w, 200, reply)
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
	claude := next("oauth_anthropic")
	if claude.Key != chatRuntimeKey(p, f.session, 0) {
		t.Fatal(claude)
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,queue_input) VALUES($1,$3,'user','failed historical message','failed','{}'),($2,$3,'user','queued future message','queued','{"canceling":true}')`, id(), id(), f.session)
	before := one(ctx, a.db, "SELECT unread_count,last_message_preview,last_message_at FROM bot_sessions WHERE id=$1", f.session)
	patch("oauth_openai-codex", "alpha", "high")
	after := one(ctx, a.db, "SELECT unread_count,last_message_preview,last_message_at FROM bot_sessions WHERE id=$1", f.session)
	if string(before) != string(after) {
		t.Fatal("admin write changed session view")
	}
	assertSession(f.session, "oauth_anthropic", "fixture/two", "off", "oauth_anthropic-native-"+claude.Turn[:8], 0, false)
	assertSession(other, "oauth_anthropic", "fixture/two", "off", "", 0, false)
	assertLazy()
	// A genuinely empty conversation is switched without history or a divider.
	emptyAPI := foregroundTestAPI{t, a, p, bot, empty}
	emptyAPI.send("first empty turn", "queue", nil, 200)
	req := next("oauth_openai-codex")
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
	req = next("oauth_openai-codex")
	assertContext(req, "first new turn", "real user history", "reply oauth_anthropic", "[redacted]")
	if req.Ref != "" || req.Key != chatRuntimeKey(p, f.session, 1) {
		t.Fatal(req)
	}
	assertSession(f.session, "oauth_openai-codex", "alpha", "high", "", 1, true)
	if countDivider(f.session) != 0 || !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND engine_handoff->>'divider_message_id'=''", f.session) {
		t.Fatal("handoff must be silent")
	}
	patch(googleID, "alpha", "high")
	fail.Store(false)
	f.call(a.retryChatSession, "POST", f.session, string(mustJSON(map[string]any{"message_id": retry["message_id"]})), "", 200)
	req = next(googleID)
	assertContext(req, "first new turn", "reply oauth_anthropic")
	ref := "oauth_google-native-" + req.Turn[:8]
	assertSession(f.session, googleID, "alpha", "high", ref, 2, false)
	if !exists(ctx, a.db, "SELECT FROM bot_sessions WHERE id=$1 AND memory_seen_seq IS NOT NULL", f.session) {
		t.Fatal("successful handoff failed to confirm memory")
	}
	patch(googleID, "beta", "low")
	assertSession(f.session, googleID, "alpha", "high", ref, 2, false)
	f.send("second new turn", "queue", nil, 200)
	req = next(googleID)
	if req.Prompt != "second new turn" || req.Ref != ref || req.Model != "beta" || req.Thinking != "low" {
		t.Fatal(req)
	}
	ref = "oauth_google-native-" + req.Turn[:8]
	assertSession(f.session, googleID, "beta", "low", ref, 2, false)

	// Admin updates never interrupt a running turn. The FIFO successor
	// sees the old completed reply, even if it was enqueued before the reply.
	hold.Lock()
	gates["old in flight"] = make(chan struct{})
	hold.Unlock()
	done := f.asyncSend("old in flight")
	old := next(googleID)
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
	patch("oauth_openai-codex", "alpha", "high")
	assertSession(f.session, googleID, "beta", "low", ref, 2, false)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND active_turn_engine='oauth_google' AND active_turn_generation=2", f.session, old.Turn) {
		t.Fatal("switch interrupted turn")
	}
	assertLazy()
	releaseAll()
	assertAsyncCode(t, done, 200)
	assertSession(f.session, googleID, "beta", "low", "oauth_google-native-"+old.Turn[:8], 2, false)
	stopQueue := runForegroundTestQueue(a)
	defer stopQueue()
	req = next("oauth_openai-codex")
	assertContext(req, "queued next turn", "old in flight", "old in-flight reply")
	if req.Ref != "" || req.Key != chatRuntimeKey(p, f.session, 3) {
		t.Fatal(req)
	}
	f.waitReply(queued, "reply oauth_openai-codex")
	req = next("oauth_openai-codex")
	if req.Prompt != "queued second turn" || req.Ref == "" {
		t.Fatal(req)
	}
	f.waitReply(second, "reply oauth_openai-codex")
	ref = "oauth_openai-codex-native-" + req.Turn[:8]
	assertSession(f.session, "oauth_openai-codex", "alpha", "high", ref, 3, false)
	patch("oauth_anthropic", "fixture/one", "off")
	f.send("back to Claude", "queue", nil, 200)
	req = next("oauth_anthropic")
	assertContext(req, "back to Claude", "reply oauth_openai-codex", "old in-flight reply")
	if req.Key == claude.Key || req.Key != chatRuntimeKey(p, f.session, 4) {
		t.Fatal("stale Claude transcript", req)
	}
	assertSession(f.session, "oauth_anthropic", "fixture/one", "off", "oauth_anthropic-native-"+req.Turn[:8], 4, false)
	f.send("Claude resumed", "queue", nil, 200)
	req = next("oauth_anthropic")
	if req.Prompt != "Claude resumed" || req.Key != chatRuntimeKey(p, f.session, 4) {
		t.Fatal(req)
	}

	patch("oauth_openai-codex", "alpha", "high")
	hold.Lock()
	gates["stop first"] = make(chan struct{})
	hold.Unlock()
	done = f.asyncSend("stop first")
	req = next("oauth_openai-codex")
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
	assertSession(f.session, "oauth_openai-codex", "alpha", "high", "", 5, true)
	f.send("after stop", "queue", nil, 200)
	req = next("oauth_openai-codex")
	assertContext(req, "after stop", "Claude resumed")
	assertSession(f.session, "oauth_openai-codex", "alpha", "high", "oauth_openai-codex-native-"+req.Turn[:8], 5, false)
	if countDivider(f.session) != 0 {
		t.Fatal("visible engine switch inserted")
	}

	foreignBot := id()
	seedTestHost(ctx, a.db, user)
	exec(ctx, a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'other','file','avatar.webp')", user, foreignBot)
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
	assertSession(other, "oauth_anthropic", "fixture/two", "off", "", 0, false)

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
		a.collaborationDispatcher().runJob(ctx, a.collaborationDispatcher().claim(ctx))
		schedule = scheduleFor(ctx, a.db, user, schedule.ID)
		if schedule.LastRunStatus != "succeeded" {
			t.Fatal(schedule)
		}
	}
	scheduleRun()
	firstSchedule := next("oauth_openai-codex")
	patch(googleID, "alpha", "high")
	scheduleRun()
	switched := next(googleID)
	if switched.Path != "/scheduled-chat" || switched.Key == firstSchedule.Key || switched.Ref != "" || strings.Contains(switched.Prompt, privateQuote) {
		t.Fatal("schedule bypassed inherited platform switch", switched)
	}
	scheduleRun()
	if req := next(googleID); req.Key != switched.Key || req.Ref == "" || strings.Contains(req.Prompt, handoffStart) {
		t.Fatal(req)
	}

	im := imFixture{a: a, p: p, bot: bot, ctx: ctx, t: t}
	event := im.external("feishu", "p2p")
	_, imSession := im.submit(event, "earlier IM history")
	patch("oauth_openai-codex", "alpha", "high")
	im.submit(event, "IM handoff input")
	if a.foregroundDispatcher().claim(ctx) != nil || !exists(ctx, a.db, "SELECT FROM admissions WHERE scope_json->>'thread'=$1 AND status='pending' HAVING count(distinct session_id)=2", imSession) {
		t.Fatal("engine switch bypassed approval")
	}
	var hook connectorView
	must(json.Unmarshal(callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/connectors", "createBotConnector", `{"kind":"webhook","inbound_enabled":true,"enabled":true,"name":"switch fixture"}`, false, 201).Body.Bytes(), &hook))
	patch(googleID, "alpha", "high")
	callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/connectors/"+hook.ID+"/test?sample=true", "testBotConnector", "", false, 202)
	if exists(ctx, a.db, "SELECT FROM admissions WHERE actor=$1", hook.ID) {
		t.Fatal("sample produced a grant")
	}
	receiptSession := newSession()
	originMessage := id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','earlier worker request','{"owner_workbench":true}')`, originMessage, receiptSession)
	targetSession := a.createChatSession(ctx, a.db, p, foreignBot, "active collaboration")
	collaboration := id()
	exec(ctx, a.db, `INSERT INTO task_cards(user_id,id,purpose,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,root_id,depth,status,title,description)
		VALUES($1,$2,'ask',$3,$4,$5,$6,$7,$2,1,'running','fixture collaboration','ongoing work')`, user, collaboration, bot, receiptSession, originMessage, foreignBot, targetSession)
	worker := id()
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,status,root_origin)
		VALUES($1,$2,$3,'cloud','claude','fixture task',$4,'running','owner_workbench')`, user, worker, bot, receiptSession)
	patch("oauth_openai-codex", "alpha", "high")
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND session_id=$2 AND status='running' AND engine='claude'", worker, receiptSession) {
		t.Fatal("switch changed worker")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM task_cards WHERE id=$1 AND origin_session_id=$2 AND target_session_id=$3 AND status='running'", collaboration, receiptSession, targetSession) {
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
	verifyBackground(next("oauth_openai-codex"), receiptSession, "/collaboration-chat", "earlier worker request", 1)
}

func TestSessionPiResume(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	patch := switchProviderFixture(t, a)
	patch(codexAccount, "alpha", "high")
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	f := foregroundTestAPI{t, a, p, bot, a.createChatSession(ctx, a.db, p, bot, "resume")}
	calls := make(chan map[string]any, 16)
	var leases sync.Map
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		must(json.NewDecoder(r.Body).Decode(&m))
		lease := r.Header.Get("X-Model-Lease")
		if _, used := leases.LoadOrStore(lease, true); lease == "" || used {
			t.Error("missing or reused model lease")
		}
		calls <- m
		message := m["message"].(string)
		if message == "partial" {
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"type":"delta","delta":"started"}`)
			fmt.Fprintln(w, `{"type":"result","body":{"history_need_handoff":true}}`)
			return
		}
		if message == "effect" {
			exec(ctx, a.db, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}' WHERE id=$1`, m["message_id"])
		}
		if message == "lost" || message == "effect" || strings.HasSuffix(message, "repeat") {
			jsonOut(w, 200, map[string]bool{"history_need_handoff": true})
			return
		}
		if message == "page" && m["memory"] == nil {
			jsonOut(w, 200, map[string]bool{"memory_need_full": true})
			return
		}
		ref, _ := m["external_session_id"].(string)
		if ref == "" {
			ref = id()
		}
		jsonOut(w, 200, map[string]any{"text": "fact " + m["model"].(string), "external_session_id": ref, "memory_ack": m["memory_sync"].(map[string]any)["current"]})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	f.send("start", "queue", nil, 200)
	first := <-calls
	var ref string
	must(a.db.QueryRow("SELECT external_session_id FROM bot_sessions WHERE id=$1", f.session).Scan(&ref))
	for _, step := range []struct {
		model, thinking string
		full            bool
	}{{"beta", "high", true}, {"beta", "low", false}, {"alpha", "high", true}} {
		patch(codexAccount, step.model, step.thinking)
		f.send("next", "queue", nil, 200)
		got := <-calls
		if got["session_key"] != first["session_key"] || got["external_session_id"] != ref || got["model"] != step.model || got["thinking"] != step.thinking || got["message"] != "next" || (got["memory"] != nil) != step.full {
			t.Fatal("wrong native branch or memory cursor", step)
		}
	}
	for _, message := range []string{"page", "lost", "repeat"} {
		status := 200
		if message == "repeat" {
			status = 503
		}
		f.send(message, "queue", nil, status)
		if len(calls) != 2 {
			t.Fatalf("expected one preflight and one retry for %s, got %d", message, len(calls))
		}
		before, after := <-calls, <-calls
		if before["turn_id"] != after["turn_id"] || before["session_key"] != after["session_key"] || after["memory"] == nil {
			t.Fatal("retry escaped current turn")
		}
		if message == "page" {
			if after["external_session_id"] != ref || after["message"] != "page" {
				t.Fatal("page request lost native history")
			}
		} else if after["external_session_id"] != nil || !strings.Contains(after["message"].(string), "fact beta") || strings.Count(after["message"].(string), handoffStart) != 1 {
			t.Fatal("missing or repeated cold history")
		}
	}
	for _, message := range []string{"partial", "effect"} {
		f.send(message, "queue", nil, 503)
		if len(calls) != 1 {
			t.Fatalf("unexpected replay after %s", message)
		}
		<-calls
	}
	exec(ctx, a.db, "UPDATE cloud_model_accounts SET binding=$2 WHERE user_id=$1 AND id=$3", providerPool, id(), codexAccount)
	for i, engine := range []string{codexAccount, "oauth_anthropic", "oauth_openrouter", "oauth_openrouter"} {
		switch i {
		case 1:
			exec(ctx, a.db, "UPDATE cloud_model_accounts SET enabled=false WHERE user_id=$1 AND id=$2", providerPool, codexAccount)
		case 2:
			exec(ctx, a.db, "DELETE FROM cloud_model_accounts WHERE user_id=$1 AND id='oauth_anthropic'", providerPool)
			exec(ctx, a.db, `INSERT INTO cloud_model_accounts(user_id,id,provider,binding,ciphertext,nonce,wrapped_dek) VALUES($1,'oauth_openrouter','openrouter',$2,'','','')`, providerPool, id())
		}
		model := "alpha"
		if i == 3 {
			model = "beta"
		}
		patch(engine, model, "high")
		f.send("cold", "queue", nil, 200)
		got := <-calls
		if got["external_session_id"] != nil || got["session_key"] != chatRuntimeKey(p, f.session, i+1) || !strings.Contains(got["message"].(string), "fact beta") {
			t.Fatal("unsafe recipient change", i)
		}
	}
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
	call := callContext{Actor: p, Bot: bot, Session: session, Turn: turn, SourceMessageID: id()}
	mid, source := id(), id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,thinking,turn_id,queue_input,reply_to_message_id)
		VALUES($1,$2,'user','','',$3,'{"owner_workbench":true}',NULL),($4,$2,'assistant','收到','private reasoning',$3,'{}',$1)`, mid, session, source, id())
	for _, name := range []string{"plan.png", "gone.png", "/private/path.png", "sk-historysecret123.png"} {
		exec(ctx, a.db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,message_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind,deleting)
			VALUES($1,$2,$3,$4,$5,$1,'private batch','private upload',$6,'image/png',10,'image',$6='gone.png')`, id(), user, bot, session, mid, name)
	}
	card := func() string {
		key := id()
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'assistant','',jsonb_build_object('activity_turn_id',$3::text))`, key, session, source)
		return key
	}
	for i, summary := range []string{"构建通过\nprivate log", "构建通过", "failed result", "pending result", "/private/data", "secret=private", "sk-historysecret123"} {
		key := id()
		exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,message_id,status,root_origin)
			VALUES($1,$2,$3,'cloud','pi','private task',$4,$5,'running','owner_workbench')`, user, key, bot, session, card())
		status := "succeeded"
		if i == 2 {
			status = "failed"
		}
		exec(ctx, a.db, "UPDATE workers SET status=$2,log_summary=$3 WHERE id=$1", key, status, summary)
		if i != 3 {
			exec(ctx, a.db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1", key)
		}
	}
	peer, key := id(), id()
	seedTestHost(ctx, a.db, user)
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'peer','file','avatar.webp')`, user, peer)
	peerSession := a.createChatSession(ctx, a.db, p, peer, "peer")
	exec(ctx, a.db, `INSERT INTO task_cards(user_id,id,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,root_id,status,description)
		VALUES($1,$2,$3,$4,$5,$6,$7,$2,'running','private request')`, user, key, bot, session, card(), peer, peerSession)
	exec(ctx, a.db, "UPDATE task_cards SET status='done',result_summary='校验完成' WHERE id=$1", key)
	exec(ctx, a.db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1", key)
	actual := a.handoffPrompt(ctx, call, "current", "", true)
	for _, want := range []string{"image (image/png): plan.png", "[redacted]", "device result: \"构建通过\"", "pai result: \"校验完成\""} {
		if strings.Count(actual, want) != 1 {
			t.Fatalf("missing or duplicate %q", want)
		}
	}
	for _, bad := range []string{"private", "gone.png", "failed result", "pending result", "historysecret"} {
		if strings.Contains(actual, bad) {
			t.Fatal("unsafe handoff", bad)
		}
	}
	other := call
	other.historyAudience = digest("foreign")
	if a.handoffPrompt(ctx, other, "current", "", true) != "current" {
		t.Fatal("metadata crossed audience")
	}
	exec(ctx, a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, mid)
	if a.handoffPrompt(ctx, call, "current", "", true) != "current" {
		t.Fatal("sensitive source leaked")
	}
	for i := 0; i < 205; i++ {
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'user',$3,clock_timestamp(),'{"owner_workbench":true}')`, id(), session, fmt.Sprintf("history-%03d", i))
	}
	actual = a.handoffPrompt(ctx, call, "current", "", true)
	if strings.Count(actual, "user:") != 200 || strings.Contains(actual, "history-004") || !strings.Contains(actual, "history-005") ||
		!strings.Contains(actual, "history-204") || !strings.Contains(actual, handoffTruncated) || strings.Index(actual, "history-005") >= strings.Index(actual, "history-204") {
		t.Fatal("count or chronology limit violated")
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'user',$3,clock_timestamp(),'{"owner_workbench":true}')`, id(), session, strings.Repeat("中文😀", 20000)+"newest-tail")
	actual = a.handoffPrompt(ctx, call, "current", "", true)
	if !utf8.ValidString(actual) || len(actual)-len("current") > handoffMaxBytes || !strings.Contains(actual, "newest-tail") || !strings.Contains(actual, handoffTruncated) {
		t.Fatal("UTF-8 byte limit violated", len(actual))
	}
}
