package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestForegroundAdmissionFact(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, api.bot, "Other")
	send := func(s, key string, explicit, direct bool) string {
		body := string(mustJSON(map[string]any{"session_id": s, "message": "test", "client_message_id": key, "explicit_queue": explicit, "awaiting_claim": true}))
		m := api.call(f.a.plainChat, "POST", api.bot, body, "", 202)["message"].(map[string]any)
		if m["awaiting_claim"] != direct {
			t.Fatalf("unexpected fact: %v", m)
		}
		return m["id"].(string)
	}
	key := id()
	first := send(f.origin, key, false, true)
	send(other, id(), false, false)
	send(f.origin, id(), false, false)
	if send(f.origin, key, false, true) != first {
		t.Fatal("replay")
	}
	job := f.a.foregroundDispatcher().claimAccount(f.ctx, f.p.UserID)
	if job == nil || job.messageID != first {
		t.Fatal("not claimed")
	}
	send(f.origin, key, false, false)
	send(other, id(), false, false)
}

func TestForegroundExplicitQueue(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	key := id()
	body := map[string]any{"session_id": f.origin, "message": "test", "client_message_id": key, "explicit_queue": true}
	m := api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(body)), "", 202)["message"].(map[string]any)
	if m["awaiting_claim"] != false {
		t.Fatal("explicit queue became direct")
	}
	delete(body, "explicit_queue")
	api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(body)), "", 409)
}

func TestChatIntentReceipt(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Test")}
	store := httptest.NewServer(&attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}})
	defer store.Close()
	for _, k := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(k, store.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	attachment := api.upload("example.txt", "fixture")
	call := func(key, text string, files []string, status int) map[string]any {
		return api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": api.session, "client_message_id": key, "message": text, "attachment_ids": files})), "", status)
	}
	files := []string{attachment}
	key := id()
	const text = "Same words"
	// Concurrent retries share one quota check, attachment binding and queue item.
	ids := make(chan string, 8)
	var wg sync.WaitGroup
	for range cap(ids) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := call(key, text, files, 202)
			if res["message"].(map[string]any)["client_message_id"] != key {
				t.Error("missing public intent key")
			}
			ids <- res["message_id"].(string)
		}()
	}
	wg.Wait()
	close(ids)
	var first string
	for mid := range ids {
		if first != "" && first != mid {
			t.Fatal("different receipts")
		}
		first = mid
	}
	if first == "" {
		t.Fatal("no admission")
	}
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1)=1 AND (SELECT count(*) FROM session_attachments WHERE message_id=$2)=1", api.session, first)
	quota := f.a.cloudStorage(f.ctx, f.a.db, f.p.UserID).UsedBytes
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, quota)
	if got := call(key, text, files, 202)["message_id"]; got != first {
		t.Fatal(got)
	}
	call(key, "different", files, 409)
	call(id(), text, nil, 413)
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, quota+1<<20)
	rt := setupQueueRuntime(t, f.a)
	j := f.a.foregroundDispatcher().claim(f.ctx)
	if j == nil || j.messageID != first {
		t.Fatal("wrong queue claim")
	}
	f.a.runBackgroundForeground(f.ctx, j)
	rt.next(text)
	if call(key, text, files, 202)["message_id"] != first || f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("completed replay enqueued")
	}
	f.fact("SELECT 1 FROM session_messages WHERE reply_to_message_id=$1", first)
	secondKey := id()
	second := call(secondKey, text, nil, 202)["message_id"].(string)
	if second == first {
		t.Fatal("independent intent lost")
	}
	api.call(f.a.cancelQueuedMessage, "DELETE", api.session, "", second, 204)
	call(secondKey, text, nil, 409)

	failedKey := id()
	failed := call(failedKey, "fail queued", nil, 202)["message_id"].(string)
	j = f.a.foregroundDispatcher().claim(f.ctx)
	f.a.runBackgroundForeground(f.ctx, j)
	f.fact("SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'", failed)
	if call(failedKey, "fail queued", nil, 202)["message_id"] != failed || f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("ordinary replay retried a failed execution")
	}
	retryRuntime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, map[string]string{"text": "retried"}) }))
	defer retryRuntime.Close()
	f.a.runtimeURL = retryRuntime.URL
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND status='sent' AND error=''", failed)
	var anchor string
	must(f.a.db.QueryRow("SELECT id FROM session_messages WHERE queue_input->>'failed_source'=$1 AND status='failed'", failed).Scan(&anchor))
	for _, retryID := range []string{anchor, anchor, failed} {
		api.call(f.a.retryChatSession, "POST", api.session, string(mustJSON(map[string]string{"message_id": retryID})), "", 200)
	}
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='user' AND content='fail queued')=1 AND (SELECT count(*) FROM session_messages WHERE reply_to_message_id=$2)=1", api.session, failed)
}

func TestToolIntentReclaimAndIndependentCalls(t *testing.T) {
	f := newCollaborationFixture(t)
	bot := f.bots[0]
	source := id()
	grant := func(turn string) string {
		token := f.cap(f.p, bot, f.origin, turn)
		c := f.a.calls[token]
		c.SourceMessageID = source
		f.a.calls[token] = c
		return token
	}
	token := grant(f.turn)
	key := digest("fixture rpc id")
	post := func(tool, op string, body map[string]string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/tools/"+tool, bytes.NewReader(mustJSON(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Skiff-Tool-Operation", op)
		w := httptest.NewRecorder()
		f.a.handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", tool, w.Code, w.Body.String())
		}
		var v map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &v))
		return v
	}
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Receiver")
	w := f.worker(target, f.bots[1], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET project_id=$2 WHERE id=$1", w, f.project)
	body := map[string]string{"kind": "delegate", "title": "Example", "body": "Review fixture", "target_worker_id": w, "to_bot_id": f.bots[1], "project_code": f.code}
	send := func(op string) any {
		return post("send_to_bot", op, body, http.StatusAccepted)["collaboration"].(map[string]any)["id"]
	}
	first := send(key)
	// A new token and new turn claim for the same source message are transport attempts, not new intent.
	turn := id()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", f.origin, turn)
	token = grant(turn)
	if send(key) != first {
		t.Fatal("reclaim created another collaboration")
	}
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM task_cards WHERE origin_session_id=$1)=1 AND (SELECT count(*) FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND target_session_id=$2 AND kind='request')=1", f.origin, target)
	// Release the initiating turn so its single receipt can run. Both members
	// must get their own projection, not two copies in either conversation.
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, 200, map[string]string{"text": "fixture reply"})
	}))
	defer runtime.Close()
	f.a.runtimeURL = runtime.URL
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	d := f.a.collaborationDispatcher()
	for n := 0; ; n++ {
		j := d.claim(f.ctx)
		if j == nil {
			break
		}
		if n >= 2 {
			t.Fatal("unexpected extra collaboration turn")
		}
		d.runJob(f.ctx, j)
	}
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='assistant' AND content<>'')=1 AND (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='')=2", f.origin)
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='user')=0 AND (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='assistant')=1", target)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", f.origin, turn)
	if send(digest("new rpc id")) == first {
		t.Fatal("independent collaboration lost")
	}
	fwdTarget := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, "Second sender conversation")
	fwdWorker := f.worker(fwdTarget, bot, "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET project_id=$1 WHERE id=$2", f.project, fwdWorker)
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", f.p.UserID, f.project, bot)
	forward := func(key string) any {
		return f.direct(token, "forward_to_session", map[string]string{"target_worker_id": fwdWorker, "message": "fixture"}, 202, digest(key))["message_id"]
	}
	forwarded := forward("forward")
	if forward("forward") != forwarded || forward("another forward") == forwarded {
		t.Fatal("wrong forwarding receipts")
	}
	deviceTurnInput(f.ctx, f.a.db, f.origin, turn, source)
	// Dispatch twice with one trusted operation, then once with another. Only two frames reach the mock device.
	f.a.nodes = map[string]*nodeConn{}
	connect, disconnect := reauditSocket(t, f.a, f.p, "codex")
	ws := connect("test-device")
	defer disconnect(ws, "test-device")
	exec(f.ctx, f.a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'test-device',$2,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", f.p.UserID, id())
	exec(f.ctx, f.a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='test-device'", f.p.UserID)
	dispatch := func(op string) any {
		return post("dispatch_worker", op, map[string]string{"node_id": "test-device", "task": "fixture"}, 202)["worker_id"]
	}
	first = dispatch(digest("dispatch"))
	if first != dispatch(digest("dispatch")) {
		t.Fatal("duplicate worker")
	}
	second := dispatch(digest("new dispatch"))
	if first == second || readSharedDispatch(t, ws).Job.ID != first || readSharedDispatch(t, ws).Job.ID != second {
		t.Fatal("wrong device frames")
	}
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM workers WHERE session_id=$1)=2", f.origin)
}

func TestInterruptIntentReplay(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Interrupt")}
	rt := setupQueueRuntime(t, f.a)
	rt.hold("replacement")
	defer rt.releaseAll()
	key := id()
	body := string(mustJSON(map[string]string{"session_id": api.session, "client_message_id": key, "delivery": "interrupt", "message": "replacement"}))
	first := api.call(f.a.plainChat, "POST", api.bot, body, "", 202)["message_id"].(string)
	turn := rt.next("replacement")
	api.waitPartial(turn.Turn, "partial replacement")
	if api.call(f.a.plainChat, "POST", api.bot, body, "", 202)["message_id"] != first {
		t.Fatal("interrupt replayed")
	}
	rt.release("replacement")
	api.waitReply(first, "reply replacement")
	if f.a.foregroundDispatcher().claim(context.Background()) != nil {
		t.Fatal("unexpected queue")
	}
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1)=2", api.session)
}
