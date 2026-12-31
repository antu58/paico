package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (api foregroundTestAPI) replyTo(mid, key, text string, status int) map[string]any {
	api.t.Helper()
	body := map[string]any{"session_id": api.session, "client_message_id": key, "message": text, "quoted_message_id": mid}
	return api.call(api.a.plainChat, "POST", api.bot, string(mustJSON(body)), "", status)
}

func (api foregroundTestAPI) history() map[string]map[string]any {
	rows := api.call(api.a.chatSessionMessages, "GET", api.session, "", "", 200)["items"].([]any)
	result := map[string]map[string]any{}
	for _, v := range rows {
		row := v.(map[string]any)
		result[row["id"].(string)] = row
	}
	return result
}

func TestQuotedMessageScopeAndReplay(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	user, assistant := id(), id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id) VALUES ($1,$2,'user','hello',$4,NULL),($3,$2,'assistant','original',$4,$1)`, user, f.origin, assistant, f.turn)
	rows := api.history()
	if rows[user]["reply_kind"] != "message" || rows[assistant]["reply_kind"] != "message" || rows[assistant]["quote"] != nil || rows[assistant]["reply_to_message_id"] != user {
		t.Fatal("internal reply link projected as quote")
	}
	key := id()
	body := map[string]any{"session_id": api.session, "client_message_id": key, "message": "why?", "quoted_message_id": assistant, "quote": map[string]string{"content": "forged"}, "task_id": id()}
	ack := api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(body)), "", 202)
	mid := ack["message_id"].(string)
	quote := ack["message"].(map[string]any)["quote"].(map[string]any)
	if quote["message_id"] != assistant || quote["role"] != "assistant" || quote["content"] != "original" || quote["answered"] == true {
		t.Fatal(quote)
	}
	if api.replyTo(assistant, key, "why?", 202)["message_id"] != mid {
		t.Fatal("duplicate admission")
	}
	api.replyTo(user, key, "why?", 409)
	self := api.replyTo(user, id(), "why?", 202)["message_id"].(string)
	if self == mid || api.history()[self]["quote"].(map[string]any)["role"] != "user" {
		t.Fatal("independent intent lost")
	}
	api.replyTo(assistant, id(), "another", 202)
	file := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
	VALUES($1,$2,'user','','{"local_files":[{"name":"plan.txt","path":"/private/plan.txt"}]}')`, file, api.session)
	if preview := api.replyTo(file, id(), "which?", 202)["message"].(map[string]any)["quote"].(map[string]any)["content"]; preview != "plan.txt" {
		t.Fatal("file-only reference must not expose the device path")
	}
	other := api
	other.session = f.a.createChatSession(f.ctx, f.a.db, f.p, api.bot, "Other")
	other.replyTo(assistant, id(), "wrong session", 409)
	other.bot = f.bots[1]
	other.session = api.session
	other.replyTo(assistant, id(), "wrong Pai", 404)
	other = api
	other.p.Subject = id()
	other.replyTo(assistant, id(), "wrong subject", 403)
	other.p.UserID = id()
	other.bot = id()
	exec(f.ctx, f.a.db, `INSERT INTO users(id,subject) VALUES($1,$2)`, other.p.UserID, other.p.Subject)
	seedTestHost(f.ctx, f.a.db, other.p.UserID)
	exec(f.ctx, f.a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Other','seed','seed.webp')`, other.p.UserID, other.bot)
	other.session = f.a.createChatSession(f.ctx, f.a.db, other.p, other.bot, "Other")
	f.a.connectTestHost(t, other.p)
	other.replyTo(assistant, id(), "wrong account", 409)
	rt := setupQueueRuntime(t, f.a)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", api.session)
	j := f.a.foregroundDispatcher().claim(f.ctx)
	if j == nil || j.messageID != mid {
		t.Fatal("wrong foreground job")
	}
	f.a.runBackgroundForeground(f.ctx, j)
	req := rt.next("why?")
	var in struct{ Quote map[string]string }
	must(json.Unmarshal(req.start.Input, &in))
	if in.Quote["quoted_role"] != "assistant" || in.Quote["reference_only"] != "original" {
		t.Fatal("missing or forged quote")
	}
	api.waitReply(mid, "reply why?")
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input='{"sensitive":[]}' WHERE id=$1`, user)
	if got := api.history()[self]["quote"].(map[string]any); len(got) != 1 || got["message_id"] != user {
		t.Fatal("unavailable source exposed")
	}
	api.replyTo(user, id(), "not visible", 409)
	exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", assistant)
	if got := api.replyTo(assistant, key, "why?", 202)["message"].(map[string]any)["quote"].(map[string]any); len(got) != 1 || got["message_id"] != assistant {
		t.Fatal("stale preview on replay")
	}
}

func TestQuotedQuestionsAtomicContinuation(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	task := f.tool(f.sender, "create_task", map[string]any{"title": "parallel"}, 201)["id"].(string)
	ask := func(question string) string {
		f.tool(f.sender, "ask_task", map[string]any{"task_id": task, "question": question}, 200)
		var mid string
		must(f.a.db.QueryRow(`SELECT id FROM decisions WHERE task_id=$1 AND payload_json#>>'{card,description}'=$2`, task, question).Scan(&mid))
		return mid
	}
	first, second := ask("color?"), ask("size?")
	ordinary := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','ordinary')`, ordinary, api.session)
	api.send("blue", "queue", nil, 202)
	api.replyTo(ordinary, id(), "blue", 202)
	f.fact("SELECT FROM decisions WHERE task_id=$1 AND status='pending' HAVING count(*)=2", task)
	rows := api.history()
	if rows[first]["reply_kind"] != "question" || rows[second]["card_status"] != nil {
		t.Fatal("missing pending question")
	}
	key := id()
	api.replyTo(second, key, "  ", 400)
	api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": api.session, "client_message_id": key, "quoted_message_id": second, "message": "yes", "delivery": "interrupt"})), "", 400)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND needs_you", api.session, f.turn)
	exec(f.ctx, f.a.db, `CREATE FUNCTION reject_reply() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic commit failure'; END $$;
 CREATE CONSTRAINT TRIGGER reject_reply AFTER INSERT ON session_intent_receipts DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_reply()`)
	api.replyTo(second, key, "large", 500)
	f.fact(`SELECT FROM decisions WHERE id=$1 AND status='pending' AND NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1) AND NOT EXISTS(SELECT FROM session_messages WHERE queue_input->>'client_message_id'=$2)`, second, key)
	exec(f.ctx, f.a.db, "DROP TRIGGER reject_reply ON session_intent_receipts")
	cursor := workspaceCursorAt(f.ctx, f.a.db, f.p.UserID).encode()
	ack := api.replyTo(second, key, "large", 202)
	r := httptest.NewRequest("GET", "/workspace/delta?message_limit=30&since="+cursor, nil).
		WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
	w := httptest.NewRecorder()
	f.a.workspaceDelta(w, r)
	var delta struct {
		Sessions []struct {
			Messages []map[string]any
		}
	}
	must(json.Unmarshal(w.Body.Bytes(), &delta))
	confirmed := false
	for _, session := range delta.Sessions {
		for _, m := range session.Messages {
			if m["id"] == second && m["card_status"] == "confirmed" {
				confirmed = true
			}
		}
	}
	if !confirmed || ack["message"].(map[string]any)["quote"].(map[string]any)["answered"] != true {
		t.Fatal("receipt or paged SSE delta omitted the answered question")
	}
	mid := ack["message_id"]
	if mid != api.replyTo(second, key, "large", 202)["message_id"] {
		t.Fatal("lost response created another answer")
	}
	api.replyTo(first, key, "large", 409)
	api.replyTo(second, id(), "late", 409)
	api.replyTo(second, key, "changed", 409)
	rows = api.history()
	ans := rows[mid.(string)]
	if rows[first]["card_status"] != nil || rows[second]["card_status"] != "confirmed" || ans["role"] != "user" || ans["task_card"] != nil || ans["quote"].(map[string]any)["message_id"] != second || ans["content"] != "large" {
		t.Fatal("wrong question or duplicate rendering")
	}
	f.fact(`SELECT FROM items i JOIN bot_sessions s ON s.id=i.session_id WHERE i.id=$1 AND i.status='needs-you' AND s.needs_you`, task)
	f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 409)
	long := strings.Repeat("文", 1997) + "待答尾记"
	longKey := id()
	original := api.replyTo(first, longKey, long, 202)["message_id"].(string)
	if api.replyTo(first, longKey, long, 202)["message_id"] != original || strings.Contains(string(mustJSON(api.history())), "待答尾记") {
		t.Fatal("duplicate or unabridged answer")
	}
	f.fact(`SELECT FROM decisions d JOIN task_cards c ON c.id=d.result_ref JOIN session_messages m ON m.id=c.origin_message_id
	WHERE d.id=$1 AND m.id=$2 AND m.content=d.answer_json->>'custom_input' AND length(m.content)=500 AND m.queue_input#>>'{full_text,length}'='2001' AND btrim(c.description)=m.content`, first, original)
	f.fact(`SELECT FROM items i JOIN bot_sessions s ON s.id=i.session_id WHERE i.id=$1 AND i.status='doing' AND NOT s.needs_you`, task)
	f.fact(`SELECT FROM event_outbox WHERE resource_id=$1 AND type='question.updated' AND payload->>'status'='confirmed' HAVING count(*)=2`, api.session)
	f.fact(`SELECT FROM task_cards WHERE task_id=$1 AND from_kind='owner' AND kind='receipt' AND status='pending' HAVING count(*)=2`, task)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", api.session)
	for range 2 {
		j := f.a.foregroundDispatcher().claim(f.ctx)
		if j == nil {
			t.Fatal("lost normal message")
		}
		f.a.finishPlainChat(f.p, api.session, j.turn, "ok", "", true)
	}
	for _, want := range []struct{ source, question, answer string }{{second, "size?", "large"}, {first, "color?", long}} {
		j, _ := f.claim()
		if j.Task != task || j.Collaboration != want.source || j.Session != api.session || !strings.Contains(j.Prompt, want.question) || !strings.Contains(j.Prompt, want.answer) {
			t.Fatal("wrong task, question or truncated continuation")
		}
		call := callContext{Actor: f.p, Bot: api.bot, Session: api.session, Turn: j.Turn, SourceMessageID: j.ID, Permission: "plain_chat", Collaboration: true}
		tx(f.ctx, f.a.db, func(q *sql.Tx) { admitWorkspaceOrigin(f.ctx, q, &call) })
		if call.SourceTaskID != task || call.TaskID != task || call.pass().direct || call.WorkspaceWriteMode != "continuation" {
			t.Fatal("owner answer lost task or became a direct grant")
		}
		if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "continued"}, nil) {
			t.Fatal("continuation did not commit")
		}
	}
	if api.replyTo(second, key, "large", 202)["message_id"] != mid || f.a.collaborationDispatcher().claim(f.ctx) != nil {
		t.Fatal("terminal replay restarted work")
	}
	exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE user_id=$1 AND id=$2", f.p.UserID, task)
	f.a.gatewayIP = "127.0.0.1"
	path := "/api/v1/sessions/" + api.session + "/messages/" + original + "/full-text"
	w = callPlatformAs(t, f.a, f.p.Subject, "GET", path, "readMessageFullText", "", false, 200)
	var out struct{ Content string }
	must(json.Unmarshal(w.Body.Bytes(), &out))
	if out.Content != long {
		t.Fatal("missing original answer")
	}
	callPlatformAs(t, f.a, f.p.Subject, "DELETE", "/api/v1/sessions/"+api.session+"/history?version="+historyVersion(f.ctx, f.a.db, f.p.UserID, api.session), "clearSessionHistory", "", false, 200)
	callPlatformAs(t, f.a, f.p.Subject, "GET", path, "readMessageFullText", "", false, 403)
}

func TestQuotedQuestionRaceAndApprovalFence(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	f.tool(f.sender, "ask_task", map[string]any{"question": "Which format?"}, 200)
	var question, task string
	must(f.a.db.QueryRow("SELECT id,task_id FROM decisions WHERE session_id=$1", api.session).Scan(&question, &task))
	for _, kind := range []string{"agent-approval", "workspace-action", "execution-route", "worker-decision"} {
		activity := id()
		tx(f.ctx, f.a.db, func(q *sql.Tx) {
			insertDecision(f.ctx, q, f.p.UserID, api.session, f.turn, task, activity, "approve?", map[string]any{"kind": kind, "worker_decision": map[string]any{"kind": "permission", "allow_custom_input": true}}, nil, nil)
		})
		if api.history()[activity]["reply_kind"] != nil {
			t.Fatal("approval exposed as conversational question", kind)
		}
		api.replyTo(activity, id(), "approve", 409)
	}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			body := map[string]string{"session_id": api.session, "client_message_id": id(), "message": "yes", "quoted_message_id": question}
			r := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(body)))).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			r.SetPathValue("id", api.bot)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.plainChat)).ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	codes := map[int]int{}
	for range 2 {
		codes[<-results]++
	}
	if codes[202] != 1 || codes[409] != 1 {
		t.Fatal(codes)
	}
	f.fact(`SELECT FROM decisions WHERE task_id=$1 AND status='pending' HAVING count(*)=4`, task)
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND needs_you`, api.session)
	f.fact(`SELECT FROM session_messages WHERE queue_input->>'quoted_message_id'=$1 HAVING count(*)=1`, question)
}

func TestQuotedExpiredQuestion(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	task := f.tool(f.sender, "ask_task", map[string]any{"question": "old?"}, 200)["id"].(string)
	var stale string
	must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1", task).Scan(&stale))
	tx(f.ctx, f.a.db, func(q *sql.Tx) {
		userLock(f.ctx, q, f.p.UserID)
		for _, state := range []string{"canceled", "reopen", "needs-you"} {
			f.a.changeTask(f.ctx, q, f.p, task, "", state, input{"question": mustJSON("new?")})
		}
	})
	api.replyTo(stale, id(), "late", 409)
	// Historical links to a revoked question retain only the source ID.
	link := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
 VALUES($1,$2,'user','old reply',jsonb_build_object('quoted_message_id',$3::text))`, link, api.session, stale)
	if got := api.history()[link]["quote"].(map[string]any); len(got) != 1 || got["message_id"] != stale {
		t.Fatal("stale question still has a preview")
	}
	f.fact("SELECT FROM decisions WHERE task_id=$1 AND task_epoch=2 AND status='pending'", task)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", api.session)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", stale)
}

func TestQuotedLegacyItemVersion(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	item := platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks", "createTask", `{"title":"Review"}`, false, 201))
	key := item["id"].(string)
	task := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/tasks/"+key, "updateTask", `{"status":"needs-you"}`, false, 200))
	var session, question string
	must(a.db.QueryRow(`SELECT session_id,id FROM decisions WHERE task_id=$1`, key).Scan(&session, &question))
	api := foregroundTestAPI{t, a, p, bot, session}
	valid := strings.Repeat("文", 1997) + "验收尾记"
	body := map[string]any{"session_id": session, "message": valid, "quoted_message_id": question, "client_message_id": id()}
	send := func(status int) any {
		mid := api.call(a.plainChat, "POST", bot, string(mustJSON(body)), "", status)["message_id"]
		if status != 202 && exists(t.Context(), a.db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND starts_with(bot_id,$2)", p.UserID, bot+":"+session+":") {
			t.Fatalf("rejected answer (%d) blocked session cache", status)
		}
		return mid
	}
	send(400)
	body["expected_version"] = task["version"].(float64) + 1
	send(409)
	if api.history()[question]["card_status"] != nil {
		t.Fatal("stale version settled")
	}
	body["expected_version"] = task["version"]
	body["message"] = strings.Repeat("文", 4001)
	send(400)
	body["message"] = valid
	cursor := workspaceCursorAt(context.Background(), a.db, p.UserID).encode()
	mid := send(202)
	if mid != send(202) {
		t.Fatal("item answer not replayable")
	}
	delta := platformObject(t, callPlatform(t, a, "GET", "/api/v1/workspace/delta?message_limit=30&since="+cursor, "workspaceDelta", "", false, 200))
	row := delta["sessions"].([]any)[0].(map[string]any)
	msgs := row["messages"].([]any)
	if row["id"] != session || row["needs_you"] != false || len(msgs) != 2 || msgs[0].(map[string]any)["card_status"] != "confirmed" || msgs[1].(map[string]any)["id"] != mid || msgs[1].(map[string]any)["quote"].(map[string]any)["message_id"] != question {
		t.Fatal("reconnected client lost the answer")
	}
	body["client_message_id"] = id()
	send(409)
	if !exists(context.Background(), a.db, "SELECT FROM items WHERE id=$1 AND status='done' AND decision=$2", key, textOpening(valid)) {
		t.Fatal("missing item decision")
	}
	if strings.Contains(string(mustJSON(api.history())), "验收尾记") {
		t.Fatal("history exposed the decision")
	}
	path := "/api/v1/sessions/" + session + "/messages/" + mid.(string) + "/full-text"
	res := callPlatformAs(t, a, p.Subject, "GET", path, "readMessageFullText", "", false, 200)
	var answer struct{ Content string }
	must(json.Unmarshal(res.Body.Bytes(), &answer))
	if answer.Content != valid {
		t.Fatal("wrong original")
	}
	callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+session+"/history?version="+historyVersion(t.Context(), a.db, p.UserID, session), "clearSessionHistory", "", false, 200)
	callPlatformAs(t, a, p.Subject, "GET", path, "readMessageFullText", "", false, 403)
	if exists(t.Context(), a.db, "SELECT FROM items WHERE id=$1 AND strpos(decision,'验收尾记')>0", key) {
		t.Fatal("item retained original")
	}
}
