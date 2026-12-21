package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func lazyChatBody(session, key, message string) string {
	return string(mustJSON(map[string]string{"new_session_id": session, "client_message_id": key, "message": message}))
}

func requireReceipt(t *testing.T, receipt map[string]any, session, message string) string {
	t.Helper()
	s, sok := receipt["session"].(map[string]any)
	m, mok := receipt["message"].(map[string]any)
	if !sok || !mok || s["id"] != session || receipt["session_id"] != session || m["session_id"] != session ||
		m["id"] != receipt["message_id"] || m["content"] != message || receipt["queued"] != (m["status"] == "queued") {
		t.Fatal("incorrect accepted receipt", receipt)
	}
	return receipt["message_id"].(string)
}

func TestLazyChatAtomicAdmissionAndReplay(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], id()}
	key, message := id(), "第一条聊天"
	body := lazyChatBody(api.session, key, message)
	// Multiple concurrent HTTP admissions simulate a lost response being
	// retried before the original request has returned.
	type result struct {
		code int
		body string
	}
	responses := make(chan result, 8)
	for range cap(responses) {
		go func() {
			r := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			r.SetPathValue("id", api.bot)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.plainChat)).ServeHTTP(w, r)
			responses <- result{w.Code, w.Body.String()}
		}()
	}
	var first string
	for range cap(responses) {
		res := <-responses
		if res.code != 202 {
			t.Fatalf("concurrent first admission: %d %s", res.code, res.body)
		}
		var response map[string]any
		must(json.Unmarshal([]byte(res.body), &response))
		mid := requireReceipt(t, response, api.session, message)
		if first != "" && first != mid {
			t.Fatal("replay generated a second message", res.body)
		}
		first = mid
	}
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND title=$2 AND chat_engine='oauth_google' AND chat_model='fixture/two' AND chat_thinking='off'`, api.session, message)
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1)=1
		AND (SELECT count(*) FROM session_messages WHERE session_id=$1 AND status='queued')=1`, api.session)
	f.fact(`SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_type='message' AND resource_id=$1 AND delta_session_id=$2`, first, api.session)
	f.fact(`SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_type='session' AND resource_id=$1`, api.session)
	if conflict := api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(api.session, key, "changed request"), "", 409); conflict["code"] != "INTENT_CONFLICT" {
		t.Fatal(conflict)
	}
	// A distinct key may not send a second first turn even while the
	// original is queued. The next turn must use session_id.
	conflict := api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(api.session, id(), "other"), "", 409)
	if conflict["code"] != "SESSION_ID_CONFLICT" {
		t.Fatal(conflict)
	}
	rt := setupQueueRuntime(t, f.a)
	rt.hold(message)
	stop := runForegroundTestQueue(f.a)
	defer func() { rt.releaseAll(); stop() }()
	started := rt.next(message)
	if started.Session != chatRuntimeKey(f.p, api.session, 0) {
		t.Fatal("wrong runtime session", started)
	}
	if mid := requireReceipt(t, api.call(f.a.plainChat, "POST", api.bot, body, "", 202), api.session, message); mid != first {
		t.Fatal("running replay changed message ID")
	}
	second := api.queued("second", nil)
	api.waitPartial(started.Turn, "partial "+message)
	rt.release(message)
	rt.next("second")
	api.waitReply(first, "reply "+message)
	api.waitReply(second, "reply second")
	if mid := requireReceipt(t, api.call(f.a.plainChat, "POST", api.bot, body, "", 202), api.session, message); mid != first {
		t.Fatal("completed replay changed message ID")
	}
	rt.hold("third")
	done := api.asyncSend("third")
	third := rt.next("third")
	api.waitPartial(third.Turn, "partial third")
	rt.hold("replacement")
	interrupt := api.send("replacement", "interrupt", nil, 202)
	rt.aborted(third)
	replacement := rt.next("replacement")
	rt.release("third")
	assertAsyncCode(t, done, 409)
	api.waitPartial(replacement.Turn, "partial replacement")
	api.call(f.a.stopChatSession, "POST", api.session, "{}", "", 200)
	rt.aborted(replacement)
	rt.release("replacement")
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, interrupt["message_id"])
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='user')=4`, api.session)
}

func TestRequestedSessionIDsValidateAndRejectConflicts(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], id()}
	create := func(session string, want int) map[string]any {
		return api.call(f.a.chatSessions, "POST", api.bot, string(mustJSON(map[string]string{"session_id": session})), "", want)
	}
	for _, invalid := range []string{"", "not-an-id", strings.ToUpper(id()), " " + id()} {
		if got := create(invalid, 400)["code"]; got != "INVALID_SESSION_ID" {
			t.Fatal(got)
		}
		if got := api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(invalid, id(), "hello"), "", 400)["code"]; got != "INVALID_SESSION_ID" {
			t.Fatal(got)
		}
	}
	for _, raw := range []string{`1`, `null`, `{}`, `[]`} {
		api.call(f.a.chatSessions, "POST", api.bot, `{"session_id":`+raw+`}`, "", 400)
		api.call(f.a.plainChat, "POST", api.bot, `{"new_session_id":`+raw+`,"message":"hello"}`, "", 400)
	}
	api.call(f.a.plainChat, "POST", api.bot, `{"session_id":"`+id()+`","new_session_id":"`+id()+`","message":"hello"}`, "", 400)
	api.call(f.a.plainChat, "POST", api.bot, `{"new_session_id":"`+id()+`","client_message_id":42,"message":"hello"}`, "", 400)
	first := create(api.session, 201)
	second := create(api.session, 200)
	if first["id"] != api.session || second["id"] != api.session || first["created_at"] != second["created_at"] {
		t.Fatal(first, second)
	}
	// Existing attachment-created sessions take the ordinary session_id
	// chat path; lazy admission cannot adopt an existing shell.
	api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(api.session, id(), "hello"), "", 409)
	api.call(f.a.chatSessionMessages, "GET", api.session, "", "", 200)
	// Optional client_message_id may be omitted, but then no replay can
	// prove that it is the original admission.
	unkeyed := id()
	unkeyedBody := string(mustJSON(map[string]string{"new_session_id": unkeyed, "message": "unkeyed", "delivery": "interrupt"}))
	requireReceipt(t, api.call(f.a.plainChat, "POST", api.bot, unkeyedBody, "", 202), unkeyed, "unkeyed")
	api.call(f.a.plainChat, "POST", api.bot, unkeyedBody, "", 409)
	otherBot := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "")
	foreign := actor{Subject: id(), UserID: id(), Expires: time.Now().Add(time.Hour)}
	foreignBot := id()
	exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", foreign.UserID, foreign.Subject)
	exec(f.ctx, f.a.db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Other owner','seed','seed.webp')", foreign.UserID, foreignBot)
	foreignSession := f.a.createChatSession(f.ctx, f.a.db, foreign, foreignBot, "")
	for _, session := range []string{otherBot, foreignSession, f.origin} {
		if create(session, 409)["code"] != "SESSION_ID_CONFLICT" ||
			api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(session, id(), "hello"), "", 409)["code"] != "SESSION_ID_CONFLICT" {
			t.Fatal("conflict code missing")
		}
	}
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id IN ($1,$2,$3))`, otherBot, foreignSession, f.origin)
	// PostgreSQL's global primary key must arbitrate a simultaneous
	// explicit-ID creation from different account locks.
	type attempt struct {
		p   actor
		bot string
	}
	type result struct {
		code int
		body string
	}
	collision := id()
	responses := make(chan result, 2)
	for _, caller := range []attempt{{f.p, api.bot}, {foreign, foreignBot}} {
		go func() {
			r := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(map[string]string{"session_id": collision})))).WithContext(context.WithValue(f.ctx, contextKey{}, caller.p))
			r.SetPathValue("id", caller.bot)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.chatSessions)).ServeHTTP(w, r)
			responses <- result{w.Code, w.Body.String()}
		}()
	}
	firstAttempt, secondAttempt := <-responses, <-responses
	if firstAttempt.code+secondAttempt.code != 201+409 || (firstAttempt.code != 201 && secondAttempt.code != 201) {
		t.Fatal("global session collision was not rejected", firstAttempt, secondAttempt)
	}
	singleFlight := id()
	for range 2 {
		go func() {
			r := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(map[string]string{"session_id": singleFlight})))).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			r.SetPathValue("id", api.bot)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.chatSessions)).ServeHTTP(w, r)
			responses <- result{w.Code, w.Body.String()}
		}()
	}
	firstAttempt, secondAttempt = <-responses, <-responses
	if firstAttempt.code+secondAttempt.code != 201+200 || (firstAttempt.code != 201 && secondAttempt.code != 201) {
		t.Fatal("same owner session creation should reuse one row", firstAttempt, secondAttempt)
	}
	// Invalid/over-quota first admission must not leave even a hidden row
	// or a durable event for the proposed session ID.
	empty, over := id(), id()
	api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(empty, id(), " "), "", 400)
	storage := f.a.cloudStorage(f.ctx, f.a.db, f.p.UserID)
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, storage.UsedBytes)
	quota := api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(over, id(), "quota failure"), "", 413)
	if quota["code"] != quotaExceededCode {
		t.Fatal(quota)
	}
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_sessions WHERE id IN ($1,$2))
		AND NOT EXISTS(SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_id IN ($1,$2))`, empty, over)
	// Omitted new fields preserve original creation and receipt behavior.
	legacy := api.call(f.a.chatSessions, "POST", api.bot, "{}", "", 201)
	if !validID.MatchString(legacy["id"].(string)) || legacy["id"] == api.session {
		t.Fatal(legacy)
	}
}

func TestUnusedSessionHistoryVisibilityAndAttachmentDelta(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], id()}
	files := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}}
	fileServer := httptest.NewServer(files)
	defer fileServer.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, fileServer.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	full := func() map[string]any {
		return api.call(f.a.workspaceSnapshot, "GET", "", "", "", 200)
	}
	delta := func(cursor string) map[string]any {
		r := httptest.NewRequest("GET", "/api/v1/workspace/delta?since="+url.QueryEscape(cursor), nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(f.a.workspaceDelta)).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("delta %d %s", w.Code, w.Body)
		}
		var out map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	check := func(snapshot map[string]any, field, idField, session string, want bool) {
		t.Helper()
		rows, ok := snapshot[field].([]any)
		if !ok {
			t.Fatal("missing", field, snapshot)
		}
		found := false
		for _, row := range rows {
			if row.(map[string]any)[idField] == session {
				found = true
			}
		}
		if found != want {
			t.Fatalf("%s visibility for %s: want %v got %v", field, session, want, found)
		}
	}
	search := func(query string) map[string]any {
		r := httptest.NewRequest("GET", "/api/v1/search?scope=sessions&q="+url.QueryEscape(query), nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(f.a.searchWorkspace)).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("search %d %s", w.Code, w.Body)
		}
		var out map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	checkEverywhere := func(session, title string, want bool) {
		t.Helper()
		check(api.call(f.a.chatSessions, "GET", api.bot, "", "", 200), "items", "id", session, want)
		check(full(), "sessions", "id", session, want)
		check(search(title), "sessions", "session_id", session, want)
	}
	checkDelta := func(d map[string]any, session string, want bool) {
		t.Helper()
		if ids, ok := d["session_ids"].([]any); !ok || len(ids) != 1 || ids[0] != session {
			t.Fatal("delta missing authoritative session ID", d)
		}
		check(d, "sessions", "id", session, want)
	}
	base := full()["cursor"].(string)
	api.call(f.a.chatSessions, "POST", api.bot, string(mustJSON(map[string]string{"session_id": api.session})), "", 201)
	checkEverywhere(api.session, "新会话", false)
	d := delta(base)
	checkDelta(d, api.session, false)
	api.call(f.a.chatSessionMessages, "GET", api.session, "", "", 200)
	attachment := api.upload("hello.txt", "hello")
	d = delta(d["cursor"].(string))
	checkDelta(d, api.session, true)
	checkEverywhere(api.session, "新会话", true)
	api.call(f.a.chatSessions, "POST", api.bot, string(mustJSON(map[string]string{"session_id": api.session})), "", 409)
	second := api.upload("another.txt", "another")
	api.call(f.a.deleteAttachment, "DELETE", attachment, "", "", 204)
	checkEverywhere(api.session, "新会话", true)
	// Failed or pending remote cleanup should remain visible for retry.
	exec(f.ctx, f.a.db, "UPDATE session_attachments SET deleting=true WHERE id=$1", second)
	checkEverywhere(api.session, "新会话", true)
	api.call(f.a.deleteAttachment, "DELETE", second, "", "", 204)
	checkDelta(delta(d["cursor"].(string)), api.session, false)
	checkEverywhere(api.session, "新会话", false)
	files.check(t, 0)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1`, api.session)
	// A hidden session is still writable by ID and the first real
	// message permanently promotes it to visible history.
	base = full()["cursor"].(string)
	rt := setupQueueRuntime(t, f.a)
	rt.hold("普通消息")
	done := api.asyncSend("普通消息")
	rt.next("普通消息")
	checkDelta(delta(base), api.session, true)
	checkEverywhere(api.session, "普通消息", true)
	rt.release("普通消息")
	assertAsyncCode(t, done, 200)
	legacy := api.call(f.a.chatSessions, "POST", api.bot, "{}", "", 201)["id"].(string)
	checkEverywhere(legacy, "新会话", false)
}

func TestUnusedSessionDefensivelyPreservesSystemAndUsedHistory(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], ""}
	newDefault := func() string { return f.a.createChatSession(f.ctx, f.a.db, f.p, api.bot, "") }
	// Default-titled rows with *only* a system reference must survive;
	// real system turns usually have additional markers or messages.
	scheduled, webhook, im, collaboration, task, worker, notice, project, renamed := newDefault(), newDefault(), newDefault(), newDefault(), newDefault(), newDefault(), newDefault(), newDefault(), newDefault()
	exec(f.ctx, f.a.db, `WITH definition AS (INSERT INTO items(user_id,id,bot_id,title) VALUES ($1,$2,$3,'schedule') RETURNING id)
 INSERT INTO scheduled_tasks(task_id,user_id,id,executor_bot_id,session_id,schedule_kind,content)
		VALUES($2,$1,$2,$3,$4,'once','fixture')`, f.p.UserID, id(), api.bot, scheduled)
	hook := id()
	exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,id,kind,name,bot_id,public_id,inbound_secret_ciphertext,config)
		VALUES($1,$2,'webhook','fixture',$3,$4,'fixture','{"inbound_enabled":true}')`, f.p.UserID, hook, api.bot, id())
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET connector_id=$2,connector_kind='webhook' WHERE id=$1`, webhook, hook)
	exec(f.ctx, f.a.db, `INSERT INTO bot_webhook_deliveries(id,webhook_id,event_key,session_id,user_id,bot_id,status,event_bound_at) VALUES($1,$1,'fixture',$2,$3,$4,'succeeded',now())`, hook, webhook, f.p.UserID, api.bot)
	imConnector := id()
	exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,id,kind,name,bot_id) VALUES($1,$2,'feishu','fixture',$3)`, f.p.UserID, imConnector, api.bot)
	exec(f.ctx, f.a.db, `INSERT INTO connector_inbox(user_id,connector_id,bot_id,session_id,external_chat_id,external_message_id,reply_id,sender_id,source_app_id,body,state)
		VALUES($1,$2,$3,$4,'chat','message','reply','sender','app','fixture','waiting')`, f.p.UserID, imConnector, api.bot, im)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET source_bot_id=$2 WHERE id=$1", collaboration, f.bots[1])
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,session_id,title,status) VALUES($1,$2,$3,'fixture','done')`, f.p.UserID, id(), task)
	f.worker(worker, api.bot, "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET status='canceled' WHERE session_id=$1", worker)
	exec(f.ctx, f.a.db, `INSERT INTO user_notifications(user_id,id,kind,title,message,resource_type,resource_id,status)
		VALUES($1,$2,'fixture','fixture','fixture','session',$3,'resolved')`, f.p.UserID, id(), notice)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,created_project_id) VALUES($1,$2,'assistant','fixture',$3)`, id(), project, f.project)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET title='新会话（已重命名）' WHERE id=$1", renamed)
	visible := []string{scheduled, webhook, im, collaboration, task, worker, notice, project, renamed}
	empty := newDefault()
	rows := api.call(f.a.chatSessions, "GET", api.bot, "", "", 200)["items"].([]any)
	workspace := api.call(f.a.workspaceSnapshot, "GET", "", "", "", 200)["sessions"].([]any)
	searchResult := f.a.workspaceSearch(f.ctx, f.p, parseSearchOptions("新会话", "sessions", api.bot, "", "", 50), nil)
	for _, session := range visible {
		for _, list := range [][]any{rows, workspace} {
			found := false
			for _, row := range list {
				found = found || row.(map[string]any)["id"] == session
			}
			if !found {
				t.Fatal("system/used session hidden", session)
			}
		}
		found := false
		for _, row := range searchResult.Sessions {
			found = found || row.SessionID == session
		}
		if !found {
			t.Fatal("system/used session hidden from search", session)
		}
		api.call(f.a.chatSessions, "POST", api.bot, string(mustJSON(map[string]string{"session_id": session})), "", 409)
		api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(session, id(), "collision"), "", 409)
	}
	for _, row := range searchResult.Sessions {
		if row.SessionID == empty {
			t.Fatal("pristine manual session unexpectedly visible")
		}
	}
	// A Webhook mapping can persist after explicit deletion of a session.
	// Never claim such a dangling ID for a manual chat, or new inbound
	// deliveries could be incorrectly routed into it.
	exec(f.ctx, f.a.db, "DELETE FROM bot_sessions WHERE id=$1", webhook)
	api.call(f.a.chatSessions, "POST", api.bot, string(mustJSON(map[string]string{"session_id": webhook})), "", 409)
	api.call(f.a.plainChat, "POST", api.bot, lazyChatBody(webhook, id(), "collision"), "", 409)
	f.fact(`SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM bot_sessions WHERE id=$1)`, webhook)
}
