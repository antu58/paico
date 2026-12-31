package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestWorkerDecisionConversationLifecycle(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "worker_decisions_" + id()
	exec(ctx, admin, "CREATE SCHEMA "+schema)
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	must(err)
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	defer db.Close()
	must(migrate(db))
	user, bot, subject := id(), id(), "worker-decisions-owner"
	p := actor{UserID: user, Subject: subject, Expires: time.Now().Add(time.Hour)}
	a := &app{db: db, root: t.TempDir(), sourceSecret: strings.Repeat("r", 32), nodes: map[string]*nodeConn{}, calls: map[string]callContext{}}

	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	seedTestHost(ctx, db, user)
	exec(ctx, db, "INSERT INTO bots(host_node_id,user_id,id,kind,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'secretary','Fixture','file','avatar.webp')", user, bot)
	builtin, personal := id(), id()
	exec(ctx, db, "INSERT INTO skills(user_id,id,name,scope,builtin) VALUES($1,$2,'internal','both',true),($1,$3,'personal','both',false)", user, builtin, personal)
	refs := []protocol.SkillReference{{Path: "references/fixture.md", Size: 3, Hash: digest("ref")}}
	exec(ctx, db, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content,references_manifest) VALUES($1,$2,1,$4,'manual','internal','[]'),($1,$3,1,$5,'manual','personal',$6)", user, builtin, personal, digest("internal"), digest("personal"), string(mustJSON(refs)))
	exec(ctx, db, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3),($1,$2,$4)", user, bot, builtin, personal)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,online) VALUES($1,'device',$2,'Device','server',false)", user, subject)
	exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,ready) VALUES($1,'device','device-codex','codex','Codex',false)", user)
	a.connectTestHost(t, p)
	var summaryCalls atomic.Int32
	question := protocol.WorkerQuestionPayload{Kind: "decision", Title: "请选择方案", Summary: "选择 A 或取消", Options: []protocol.WorkerOption{{ID: "retry", Label: "继续", Style: "primary"}, {ID: "cancel", Label: "取消", Style: "danger"}}, AllowCustomInput: true}
	queuePeers.Store(a, func(m protocol.Message, send func(protocol.Message) error) {
		if m.Type != protocol.TurnStart {
			return
		}
		summaryCalls.Add(1)
		var start protocol.TurnStartPayload
		must(json.Unmarshal(m.Payload, &start))
		out := protocol.TurnFinishPayload{Seq: 1, Status: "failed"}
		if strings.Contains(string(start.Input), "远端执行完成") {
			text := "远端执行完成（正式汇报）"
			out.Status = "succeeded"
			out.Text = &text
		}
		_ = send(hostEnvelope(protocol.TurnFinish, m, out))
	})
	defer queuePeers.Delete(a)
	stopQueue := runCollaborationQueueForTest(ctx, a)
	defer stopQueue()

	socketServer := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	defer socketServer.Close()
	connect := func() *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(socketServer.URL, "http", "ws", 1), nil)
		must(err)
		must(conn.WriteJSON(protocol.Message{Type: "register", NativeExecution: true, WorkerPermissions: true, HostProtocol: 1, NodeVersion: currentTestNode, UserID: user, NodeID: "device", Name: "Device", Engines: []string{"codex"}, AgentProbes: &[]protocol.AgentProbeStatus{{
			Engine: "codex", Found: true, Available: true, Runnable: true, Managed: true, Version: "0.180.0", Status: "ready", DefaultModel: "fixture", DefaultThinking: "high",
			Models:      []protocol.AgentModelCapability{{ID: "fixture", SupportedThinkingLevels: []string{"high", "max"}}},
			Permissions: []protocol.PermissionMode{{Key: "read-only", Label: "只读", LabelEN: "Read only", Default: true}},
		}}}))
		readHostRegistration(t, conn)
		return conn
	}
	ws := connect()
	defer ws.Close()
	tx(ctx, db, func(t *sql.Tx) {
		a.updateModels(ctx, t, p, "device", input{"default_worker_model": json.RawMessage(`{"engine":"codex","provider":"openai","model":"fixture","thinking":"high","permission":"read-only"}`)})
	})
	send := func(m protocol.Message) { t.Helper(); must(ws.WriteJSON(m)) }
	read := func(kind string) protocol.Message {
		t.Helper()
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m protocol.Message
		must(ws.ReadJSON(&m))
		if m.Type != kind {
			t.Fatalf("expected %s, got %+v", kind, m)
		}
		return m
	}
	readCommand := func(kind string) workerCommand {
		t.Helper()
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var cmd workerCommand
		must(ws.ReadJSON(&cmd))
		if cmd.Type != kind {
			t.Fatalf("expected %s got %+v", kind, cmd)
		}
		if !validID.MatchString(cmd.CommandID) || !validID.MatchString(cmd.DecisionID) {
			t.Fatalf("missing command identity: %+v", cmd)
		}
		must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: "worker_command_ack", WorkerID: cmd.WorkerID}, CommandID: cmd.CommandID, DecisionID: cmd.DecisionID}))
		return cmd
	}
	heartbeat := func() { send(protocol.Message{Type: "heartbeat", ActiveWorkerIDs: &[]string{}}); read("heartbeat") }
	invoke := func(fn http.HandlerFunc, pathID, tool, body, token string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, contextKey{}, p))
		r.SetPathValue("id", pathID)
		r.SetPathValue("tool", tool)
		if tool == "use_action" {
			r.Header.Set("X-Skiff-Tool-Operation", id()+id())
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		recoverHTTP(fn).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s expected %d, got %d: %s", tool, status, w.Code, w.Body.String())
		}
		var out map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	newTurn := func() (string, string, string) {
		session, turn, token := id(), id(), id()+id()
		exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id,status,active_turn_id) VALUES($1,$2,$3,'running',$4)", session, user, bot, turn)
		a.callsMu.Lock()
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: session, Turn: turn, Until: p.Expires}
		a.callsMu.Unlock()
		return session, turn, token
	}
	dispatch := func(target string) (string, string, string) {
		session, turn, token := newTurn()
		deviceTurnInput(ctx, db, session, turn, id())
		result := invoke(a.internalTool, "", "dispatch_worker", `{"task":"核查项目","node_id":"`+target+`","local_path":"/tmp/fixture"}`, token, 202)
		worker := result["worker_id"].(string)
		if !exists(ctx, db, "SELECT 1 FROM workers w JOIN bot_sessions s ON w.session_id=s.id WHERE w.id=$1 AND s.id=$2 AND s.active_turn_id=$3 AND EXISTS(SELECT 1 FROM session_messages m WHERE m.id=w.message_id AND m.content='' AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.id=w.id AND c.to_kind='device'))", worker, session, turn) {
			t.Fatal("dispatch lost session or active turn")
		}
		return session, turn, worker
	}
	wait := func(sql string, args ...any) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !exists(ctx, db, sql, args...) {
			if time.Now().After(deadline) {
				t.Fatalf("condition: %s %v", sql, args)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	qidFor := func(worker string) string {
		t.Helper()
		var qid string
		must(db.QueryRowContext(ctx, "SELECT pending_question_id FROM workers WHERE id=$1", worker).Scan(&qid))
		return qid
	}
	decision := func(session, worker, qid, option, note string, status int) {
		body := string(mustJSON(map[string]string{"worker_id": worker, "question_id": qid, "option_id": option, "custom_input": note}))
		invoke(a.answerWorkerDecision, session, "", decisionInput(db, session, body), "", status)
	}
	for _, permission := range []string{"read_only", "lookup_only"} {
		token := id() + id()
		a.callsMu.Lock()
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: permission, Until: p.Expires}
		a.callsMu.Unlock()
		invoke(a.internalTool, "", "dispatch_worker", `{"task":"forbidden","node_id":"device"}`, token, 403)
	}
	session, turn, token := newTurn()
	deviceTurnInput(ctx, db, session, turn, id())
	dispatchResult := invoke(a.internalTool, "", "use_action", `{"action":"cards.send","input":{"description":"核查项目","to":"device:device","thinking":"max","local_path":"/tmp/fixture"}}`, token, 202)
	worker := dispatchResult["activity"].(string)
	if dispatchResult["model"] != "fixture" || dispatchResult["thinking"] != "max" || !exists(ctx, db, "SELECT FROM ("+chatCardProjection+") c WHERE id=$1 AND model='fixture' AND thinking='max'", worker) {
		t.Fatal("submission or card lost the one-shot model")
	}
	j := read("dispatch").Job
	if j == nil || !j.NativeExecution || j.ID != worker || j.Engine != "codex" || j.Permission != "read-only" || j.Thinking != "max" || j.Provider != "openai" || j.Model != "fixture" {
		t.Fatalf("wrong dispatch %+v", j)
	}
	if len(j.Skills) != 1 || j.Skills[0].ID != personal || len(j.Skills[0].References) != 1 {
		t.Fatal("initial dispatch leaked internal skill or lost manifest", j.Skills)
	}
	for _, choice := range []string{"allow", "deny"} {
		request := id()
		send(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker, Question: &protocol.WorkerQuestionPayload{Kind: "permission", ExpiresAt: time.Now().Add(time.Minute), LiveRequest: request, Title: "执行命令", Summary: "touch fixture", Options: []protocol.WorkerOption{{ID: "allow", Label: "允许本次"}, {ID: "deny", Label: "拒绝"}}}})
		wait("SELECT FROM workers WHERE id=$1 AND status='waiting_user'", worker)
		qid := qidFor(worker)
		if !exists(ctx, db, `SELECT FROM decisions d JOIN agent_nodes n ON n.user_id=d.user_id AND n.id='device'
        WHERE d.target_id=$1 AND d.status='pending' AND d.expires_at>now() AND d.expires_at<=now()+interval '1 minute'
        AND d.payload_json#>>'{proposal,connection_id}'=n.connection_id AND d.payload_json#>>'{proposal,request_id}'=$2
        AND (d.payload_json->'card')::text NOT LIKE '%'||$2||'%'`, worker, request) {
			t.Fatal("live permission missing deadline or private receiver binding")
		}
		decision(session, worker, qid, choice, "", 200)
		response := read(protocol.WorkerPermissionResult)
		if response.RequestID != request || response.Status != choice || response.WorkerID != worker || !exists(ctx, db, "SELECT FROM workers WHERE id=$1 AND status='running' AND resume_history='[]'", worker) {
			t.Fatal("approval replayed as resume")
		}
	}
	// Simulate a worker pinned by a release prior to the platform-skill
	// separation. Resumption must not send that internal pin to the node.
	exec(ctx, db, "INSERT INTO worker_skills(user_id,worker_id,skill_id,version) VALUES($1,$2,$3,1)", user, worker, builtin)
	if !a.finishPlainChat(p, session, turn, "已提交", "", true) {
		t.Fatal("planning reply lost")
	}
	wait("SELECT 1 FROM bot_sessions WHERE id=$1 AND status='running' AND active_turn_id IS NULL", session)
	must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker}, Question: &workerQuestionWire{WorkerQuestionPayload: question, SessionRef: "engine-session-one"}}))
	heartbeat()
	qid := qidFor(worker)
	wait("SELECT 1 FROM bot_sessions s JOIN decisions m ON m.session_id=s.id WHERE s.id=$1 AND s.needs_you AND s.unread_count>0 AND s.status='idle' AND (m.payload_json->'card')->>'kind'='worker-decision' AND (m.payload_json->'card')->'worker_decision'->>'question_id'=$2", session, qid)
	if summaryCalls.Load() != 0 {
		t.Fatal("question incorrectly invoked cloud model")
	}
	decision(session, worker, qid, "bad", "", 400)
	if !exists(ctx, db, `SELECT 1 FROM workers w JOIN decisions d ON `+pendingWorkerDecision+` WHERE w.id=$1 AND session_ref='engine-session-one' AND (d.payload_json#>'{card,worker_decision}')->>'title'=$2 AND (d.payload_json#>'{card,worker_decision}')->>'summary'=$3`, worker, question.Title, question.Summary) {
		t.Fatal("question engine context was not persisted")
	}
	// Reject the transaction at commit (after the row and command writes).
	// A decision must not reach the node or change the card in this case.
	exec(ctx, db, `CREATE FUNCTION reject_test_command() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture commit failure'; END $$;
    CREATE CONSTRAINT TRIGGER reject_test_command AFTER INSERT ON worker_commands DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_test_command()`)
	decision(session, worker, qid, "retry", "commit must fail", 500)
	heartbeat()
	if !exists(ctx, db, "SELECT 1 FROM workers w JOIN decisions m ON m.session_id=w.session_id WHERE w.id=$1 AND w.status='waiting_user' AND w.pending_question_id=$2 AND jsonb_array_length(w.resume_history)=0 AND (m.payload_json->'card')->'worker_decision'->>'question_id'=$2 AND m.status='pending'", worker, qid) || exists(ctx, db, "SELECT 1 FROM worker_commands WHERE worker_id=$1", worker) {
		t.Fatal("failed commit changed decision state")
	}
	exec(ctx, db, "DROP TRIGGER reject_test_command ON worker_commands; DROP FUNCTION reject_test_command()")
	// Waiting survives an offline connection, and decisions remain retryable.
	a.nodesMu.Lock()
	stale := a.nodes[nodeKey(user, "device")]
	a.nodesMu.Unlock()
	ws.Close()
	wait("SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device' AND NOT online", user)
	_, _, offlineToken := newTurn()
	offline := invoke(a.internalTool, "", "dispatch_worker", `{"task":"核查项目","node_id":"device"}`, offlineToken, 409)
	if offline["code"] != "NODE_OFFLINE" || offline["execution_route"] == nil {
		t.Fatalf("wrong route failure: %+v", offline)
	}
	// Model the decision handler capturing a connection just as its socket
	// closes. WriteJSON must fail, but the committed command must survive.
	a.nodesMu.Lock()
	a.nodes[nodeKey(user, "device")] = stale
	a.nodesMu.Unlock()
	decision(session, worker, qid, "retry", "补充说明", 200)
	wait(`SELECT 1 FROM decisions WHERE session_id=$1 AND (payload_json->'card')#>>'{worker_decision,question_id}'=$2 AND answer_json->>'option_label'='继续' AND answer_json->>'custom_input'='补充说明'`, session, qid)
	wait("SELECT 1 FROM worker_commands WHERE worker_id=$1 AND decision_id=$2 AND delivered_at IS NULL", worker, qid)
	wait("SELECT FROM workers w JOIN task_cards c USING(user_id,id) WHERE w.id=$1 AND w.status='queued' AND c.status='pending'", worker)
	ws = connect()
	defer ws.Close()
	resumed := readCommand(protocol.WorkerResume)
	if resumed.Job.Permission != "read-only" || resumed.Job.Thinking != "max" || resumed.Job.Model != "fixture" || resumed.Job.Provider != "openai" || resumed.Job.ID != worker || len(resumed.Job.ResumeHistory) != 1 || resumed.Decision == nil || resumed.Decision.CustomInput != "补充说明" {
		t.Fatalf("bad resume: %+v", resumed)
	}
	if resumed.Job.SessionRef != "engine-session-one" || resumed.Decision.QuestionTitle != question.Title || resumed.Decision.QuestionSummary != question.Summary || resumed.Job.ResumeHistory[0].QuestionTitle != question.Title || resumed.Job.ResumeHistory[0].QuestionSummary != question.Summary {
		t.Fatal("resume lost original engine and question context", resumed)
	}
	wait("SELECT 1 FROM worker_commands WHERE worker_id=$1 AND decision_id=$2 AND delivered_at IS NOT NULL AND payload='{}'", worker, qid)
	if len(resumed.Job.Skills) != 1 || resumed.Job.Skills[0].ID != personal || len(resumed.Job.Skills[0].References) != 1 {
		t.Fatal("resumed job leaked internal skill or lost manifest", resumed.Job.Skills)
	}
	wait("SELECT 1 FROM bot_sessions s JOIN decisions m ON m.session_id=s.id WHERE s.id=$1 AND s.status='running' AND NOT s.needs_you AND m.status='accepted' AND (m.payload_json->'card')->'worker_decision'->>'question_id'=$2", session, qid)
	decision(session, worker, qid, "retry", "", 409)
	var commands int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM worker_commands WHERE worker_id=$1 AND decision_id=$2", worker, qid).Scan(&commands))
	if commands != 1 {
		t.Fatal("duplicate decision queued another command")
	}
	// A second suspension retains the complete ordered history.
	free := question
	free.Options = nil
	must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker}, SessionRef: "engine-session-two", Question: &workerQuestionWire{WorkerQuestionPayload: free}}))
	heartbeat()
	secondQID := qidFor(worker)
	if secondQID == qid {
		t.Fatal("reused question ID")
	}
	api := foregroundTestAPI{t, a, p, bot, session}
	var activity string
	must(db.QueryRow("SELECT id FROM decisions WHERE session_id=$1 AND status='pending'", session).Scan(&activity))
	key := id()
	answer := strings.Repeat("蓝", 1000) + strings.Repeat("a", 1087) + "QAFinal42" // 4096 UTF-8 bytes
	api.replyTo(activity, key, answer+"!", 400)
	wait("SELECT FROM decisions WHERE id=$1 AND status='pending' AND NOT EXISTS (SELECT FROM worker_commands WHERE worker_id=$2 AND decision_id=$3)", activity, worker, secondQID)
	if api.history()[activity]["reply_kind"] != "question" || api.replyTo(activity, key, answer, 202)["message_id"] != api.replyTo(activity, key, answer, 202)["message_id"] {
		t.Fatal("free-text answer not replayable")
	}
	api.replyTo(activity, id(), "another answer", 409)
	// Drop the first delivery before ACK. Only the bounded command survives;
	// registration resolves the same original and reuses the command ID.
	var lost workerCommand
	must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
	must(ws.ReadJSON(&lost))
	if lost.Decision == nil || lost.Decision.CustomInput != answer || lost.Decision.AnswerMessage != "" {
		t.Fatal("first delivery lost the original or exposed its reference")
	}
	if strings.Contains(string(mustJSON(api.history())), "QAFinal42") || !exists(ctx, db, `SELECT FROM decisions d JOIN workers w ON d.target_id=w.id JOIN worker_commands c ON c.worker_id=w.id WHERE d.id=$1 AND c.id=$2 AND c.delivered_at IS NULL AND strpos(d.answer_json::text||w.resume_history::text||c.payload::text,'QAFinal42')=0`, activity, lost.CommandID) {
		t.Fatal("long decision leaked into card, resume history or durable command")
	}
	must(ws.Close())
	wait("SELECT FROM agent_nodes WHERE user_id=$1 AND id='device' AND NOT online", user)
	ws = connect()
	defer ws.Close()
	second := readCommand(protocol.WorkerResume)
	if second.CommandID != lost.CommandID {
		t.Fatal("reconnect created a new resume")
	}
	if second.Decision.OptionID != "custom" || second.Decision.CustomInput != answer || len(second.Job.ResumeHistory) != 2 || second.Job.ResumeHistory[1].CustomInput != answer || second.Job.ResumeHistory[0].QuestionID != qid || second.Job.ResumeHistory[1].QuestionID != secondQID || second.Job.SessionRef != "engine-session-two" {
		t.Fatal("replayed resume lost answer or history")
	}
	for _, prior := range []string{"", resumed.DecisionID} {
		send(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, DecisionID: prior, Status: "succeeded", Log: "stale decision"})
	}
	heartbeat()
	wait("SELECT FROM workers WHERE id=$1 AND status='queued' AND log_summary<>'stale decision'", worker)
	send(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, DecisionID: second.DecisionID, Status: "succeeded", Log: "测试任务完成"})
	heartbeat()
	wait("SELECT 1 FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.id=$1 AND s.status='idle' AND NOT s.needs_you AND (SELECT result_summary FROM task_cards WHERE origin_message_id=m.id)='测试任务完成'", session)
	wait("SELECT FROM ("+chatCardProjection+") c WHERE reply_to_card_id=$1 AND model='fixture' AND thinking='max'", worker)
	// The next question arrives during the planning turn, which must stay active.
	// Finish and clear the previous conversation before opening that turn.
	wait("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND kind='receipt' AND status IN ('done','failed')", worker)
	var answerID string
	must(db.QueryRow("SELECT id FROM session_messages WHERE session_id=$1 AND queue_input->>'quoted_message_id'=$2 AND queue_input ? 'full_text'", session, activity).Scan(&answerID))
	exec(ctx, db, "UPDATE items SET status='done' WHERE user_id=$1 AND session_id=$2", user, session)
	a.gatewayIP = "127.0.0.1"
	callPlatformAs(t, a, subject, "DELETE", "/api/v1/sessions/"+session+"/history?version="+historyVersion(ctx, db, user, session), "clearSessionHistory", "", false, 200)
	callPlatformAs(t, a, subject, "GET", "/api/v1/sessions/"+session+"/messages/"+answerID+"/full-text", "readMessageFullText", "", false, 403)
	if exists(ctx, db, `SELECT FROM workers WHERE id=$1 AND resume_history<>'[]' UNION ALL SELECT FROM worker_commands WHERE worker_id=$1 AND command_type='worker_resume'`, worker) {
		t.Fatal("cleared worker still has a resumable answer")
	}

	session, turn, worker = dispatch("device")
	if next := read("dispatch").Job; next.Model != "fixture" || next.Thinking != "high" {
		t.Fatal("one-shot choice leaked", next)
	}
	noCancel := question
	noCancel.Options = []protocol.WorkerOption{{ID: "choose_task_directory", Label: "使用目录"}}
	send(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker, Question: &noCancel})
	heartbeat()
	qid = qidFor(worker)
	wait("SELECT 1 FROM bot_sessions WHERE id=$1 AND status='running' AND needs_you AND active_turn_id=$2", session, turn)
	if !a.finishPlainChat(p, session, turn, "等待确认", "", true) {
		t.Fatal("planning reply lost while waiting")
	}
	wait("SELECT 1 FROM bot_sessions WHERE id=$1 AND status='idle' AND needs_you", session)
	api.session = session
	must(db.QueryRow("SELECT id FROM decisions WHERE session_id=$1 AND status='pending'", session).Scan(&activity))
	if api.history()[activity]["reply_kind"] != nil {
		t.Fatal("directory authorization became a question")
	}
	api.replyTo(activity, id(), "/tmp/fixture", 409)
	ws.Close()
	wait("SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device' AND NOT online", user)
	decision(session, worker, qid, "cancel", "", 200)
	wait("SELECT 1 FROM worker_commands WHERE worker_id=$1 AND decision_id=$2 AND command_type='worker_cancel' AND delivered_at IS NULL", worker, qid)
	ws = connect()
	defer ws.Close()
	if m := readCommand(protocol.WorkerCancel); m.WorkerID != worker || m.Path != "/tmp/fixture" || m.Job != nil {
		t.Fatal(m)
	}
	wait("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM worker_commands WHERE worker_id=$1 AND decision_id=$2)", worker, qid)
	decision(session, worker, qid, "cancel", "", 409)
	heartbeat()
	wait("SELECT 1 FROM workers w JOIN decisions m ON m.session_id=w.session_id JOIN bot_sessions s ON s.id=w.session_id WHERE w.id=$1 AND w.status='canceled' AND m.revocation_reason='canceled' AND s.status='idle' AND NOT s.needs_you", worker)
	// A definitive device failure retires only the matching pending question.
	session, turn, worker = dispatch("device")
	read("dispatch")
	if !a.finishPlainChat(p, session, turn, "开始执行", "", true) {
		t.Fatal("planning reply lost")
	}
	send(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker, Question: &noCancel})
	wait("SELECT FROM workers WHERE id=$1 AND status='waiting_user'", worker)
	qid = qidFor(worker)
	send(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "failed", Failure: protocol.ExecutionFailure("agent_exit_nonzero", 1, false)})
	heartbeat()
	wait("SELECT FROM workers w JOIN decisions d ON d.target_id=w.id JOIN bot_sessions s ON s.id=w.session_id WHERE w.id=$1 AND w.status='failed' AND w.pending_question_id IS NULL AND d.status='revoked' AND NOT s.needs_you", worker)
	decision(session, worker, qid, "cancel", "", 409)
	// A stale success cannot approve a pending decision.
	session, turn, worker = dispatch("device")
	read("dispatch")
	if !a.finishPlainChat(p, session, turn, "开始执行", "", true) {
		t.Fatal("planning reply lost")
	}
	send(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker, Question: &noCancel})
	wait("SELECT FROM workers WHERE id=$1 AND status='waiting_user'", worker)
	send(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "succeeded", Log: "stale"})
	heartbeat()
	wait("SELECT FROM workers WHERE id=$1 AND status='waiting_user'", worker)
	send(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "failed", Failure: protocol.ExecutionFailure("invalid_directory", 0, false)})
	heartbeat()
	wait("SELECT FROM workers w JOIN decisions d ON d.target_id=w.id JOIN bot_sessions s ON s.id=w.session_id WHERE w.id=$1 AND w.status='failed' AND w.failure->>'code'='invalid_directory' AND w.pending_question_id IS NULL AND d.status='revoked' AND NOT s.needs_you", worker)
	// A 33rd question must terminate before it creates an unanswerable card.
	session, turn, worker = dispatch("device")
	read("dispatch")
	if !a.finishPlainChat(p, session, turn, "开始执行", "", true) {
		t.Fatal("planning reply lost")
	}
	exec(ctx, db, "UPDATE workers SET resume_history=(SELECT jsonb_agg(jsonb_build_object('question_id',g::text,'option_id','retry')) FROM generate_series(1,32) g) WHERE id=$1", worker)
	send(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker, Question: &noCancel})
	if cmd := readCommand(protocol.WorkerCancel); cmd.WorkerID != worker {
		t.Fatal(cmd)
	}
	heartbeat()
	wait("SELECT 1 FROM workers w JOIN bot_sessions s ON s.id=w.session_id JOIN session_messages m ON m.session_id=s.id WHERE w.id=$1 AND w.status='failed' AND w.pending_question_id IS NULL AND NOT s.needs_you AND s.status='idle' AND (SELECT result_summary FROM task_cards WHERE origin_message_id=m.id) LIKE '%交互确认次数已达上限，任务已自动结束%'", worker)
	if exists(ctx, db, "SELECT 1 FROM decisions WHERE session_id=$1 AND (payload_json->'card')->>'kind'='worker-decision'", session) {
		t.Fatal("33rd question created a card")
	}
	// A second personal node answers and resumes using the same durable protocol.
	connectRemote, closeRemote := reauditSocket(t, a, p, "claude")
	remote := connectRemote("remote")
	defer closeRemote(remote, "remote")
	session, turn, worker = dispatch("remote")
	if !a.finishPlainChat(p, session, turn, "已提交远端", "", true) {
		t.Fatal("remote plan lost")
	}
	frame := readSharedDispatch(t, remote)
	if frame.Job == nil || frame.Job.ID != worker {
		t.Fatal(frame)
	}
	must(remote.WriteJSON(workerMessage{Message: protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker}, Question: &workerQuestionWire{WorkerQuestionPayload: question, SessionRef: "remote-engine-session"}}))
	wait("SELECT 1 FROM workers WHERE id=$1 AND status='waiting_user'", worker)
	qid = qidFor(worker)
	decision(session, worker, qid, "", "  ", 400)
	decision(session, worker, qid, "", "远端确认", 200)
	wait(`SELECT 1 FROM decisions WHERE session_id=$1 AND (payload_json->'card')#>>'{worker_decision,question_id}'=$2 AND answer_json->>'custom_input'='远端确认' AND status='accepted'`, session, qid)
	command := reauditReadCommand(t, remote, protocol.WorkerResume)
	remoteJob := command.Job
	if remoteJob.SessionRef != "remote-engine-session" || len(remoteJob.ResumeHistory) != 1 || remoteJob.ResumeHistory[0].CustomInput != "远端确认" || remoteJob.ResumeHistory[0].QuestionTitle != question.Title {
		t.Fatal(command)
	}
	must(remote.WriteJSON(workerMessage{Message: protocol.Message{Type: "worker_command_ack", WorkerID: worker}, CommandID: command.CommandID, DecisionID: command.DecisionID}))
	must(remote.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, DecisionID: command.DecisionID, Status: "succeeded", Log: "远端执行完成"}))
	wait("SELECT 1 FROM workers w JOIN bot_sessions s ON s.id=w.session_id JOIN session_messages m ON m.session_id=s.id WHERE w.id=$1 AND w.status='succeeded' AND s.status='idle' AND NOT s.needs_you AND (SELECT result_summary FROM task_cards WHERE origin_message_id=m.id)='远端执行完成'", worker)
	wait("SELECT 1 FROM session_messages WHERE session_id=$1 AND content='远端执行完成（正式汇报）'", session)
	wait("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM worker_commands WHERE worker_id=$1 AND decision_id=$2)", worker, qid)

	original := t.TempDir()
	must(os.WriteFile(original+"/report", []byte("unchanged"), 0600))
	for _, option := range []string{"retry", "choose_task_directory", "cancel"} {
		s, tr, w := dispatch("device")
		read("dispatch")
		if !a.finishPlainChat(p, s, tr, "已提交", "", true) {
			t.Fatal("planner")
		}
		exec(ctx, db, "UPDATE workers SET local_path=$2 WHERE id=$1", w, original)
		q := question
		q.Options = append(q.Options, protocol.WorkerOption{ID: "choose_task_directory", Label: "目录"})
		exec(ctx, db, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type) SELECT user_id,task_id,task_epoch,id,'system','review.requested' FROM workers WHERE id=$1`, w)
		must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: protocol.WorkerQuestion, WorkerID: w}, Question: &workerQuestionWire{WorkerQuestionPayload: q}}))
		heartbeat()
		decision(s, w, qidFor(w), option, t.TempDir(), 200)
		if cmd := readCommand(protocol.WorkerCancel); cmd.WorkerID != w || cmd.Path != original || cmd.Job != nil {
			t.Fatal("legacy work could reach CLI")
		}
		if b, err := os.ReadFile(original + "/report"); err != nil || string(b) != "unchanged" {
			t.Fatal("original changed", err)
		}
		if !exists(ctx, db, `SELECT FROM workers w JOIN bot_sessions s ON s.id=w.session_id WHERE w.id=$1 AND w.status='canceled' AND NOT s.needs_you AND ($2='cancel' OR w.log_summary LIKE '%重新发起%') AND NOT EXISTS(SELECT FROM worker_commands WHERE worker_id=w.id AND command_type='worker_resume')`, w, option) {
			t.Fatal(option)
		}
	}
	for _, scope := range []string{"bot", "worker", "both"} {
		exec(ctx, db, "UPDATE skills SET scope=$2 WHERE id=$1", personal, scope)
		s, tr, w := dispatch("device")
		job := read("dispatch").Job
		if (len(job.Skills) == 1) != (scope != "bot") {
			t.Fatal(scope, job.Skills)
		}
		if !a.finishPlainChat(p, s, tr, "已提交", "", true) {
			t.Fatal("planner")
		}
		must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: protocol.WorkerQuestion, WorkerID: w}, Question: &workerQuestionWire{WorkerQuestionPayload: question}}))
		heartbeat()
		exec(ctx, db, "UPDATE skills SET scope='bot' WHERE id=$1", personal)
		decision(s, w, qidFor(w), "retry", "", 200)
		resumed := readCommand(protocol.WorkerResume).Job
		if len(resumed.Skills) != len(job.Skills) {
			t.Fatal("scope changed frozen snapshot", scope)
		}
		send(protocol.Message{Type: protocol.WorkerResult, WorkerID: w, DecisionID: resumed.ResumeHistory[0].QuestionID, Status: "succeeded", Log: "done"})
		heartbeat()
	}
	// A fast physical worker can finish while the remote planner still owns
	// its turn; node heartbeats must not wait on a reply.
	func() {
		session, turn, worker := dispatch("device")
		read("dispatch")
		send(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "succeeded", Log: "快速完成"})
		heartbeat()
		wait("SELECT 1 FROM bot_sessions WHERE id=$1 AND status='running' AND active_turn_id=$2", session, turn)
		if !a.finishPlainChat(p, session, turn, "规划完成", "", true) {
			t.Fatal("planning turn was overwritten")
		}
		wait("SELECT 1 FROM bot_sessions WHERE id=$1 AND status='idle' AND active_turn_id IS NULL", session)
	}()
	// No other connection may inherit a pending native tool callback.
	s, tr, w := dispatch("device")
	read("dispatch")
	if !a.finishPlainChat(p, s, tr, "已提交", "", true) {
		t.Fatal("planner")
	}
	send(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: w, Question: &protocol.WorkerQuestionPayload{Kind: "permission", ExpiresAt: time.Now().Add(time.Minute), LiveRequest: id(), Title: "命令", Summary: "touch fixture", Options: []protocol.WorkerOption{{ID: "allow", Label: "允许"}, {ID: "deny", Label: "拒绝"}}}})
	wait("SELECT FROM workers WHERE id=$1 AND status='waiting_user'", w)
	pending := qidFor(w)
	ws.Close()
	wait("SELECT FROM workers WHERE id=$1 AND status='failed' AND pending_question_id IS NULL", w)
	decision(s, w, pending, "allow", "", 409)
	var bots int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM bots WHERE user_id=$1", user).Scan(&bots))
	if bots != 1 {
		t.Fatalf("execution created visible member records: %d", bots)
	}
	wait("SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='worker.updated'", user)
}

func TestWorkerPermissionLifecycle(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, user := f.ctx, f.a.db, f.p.UserID
	generation := id()
	exec(ctx, db, "UPDATE agent_nodes SET online=true,connection_id=$2,connection_expires_at=now()+interval '1 hour' WHERE user_id=$1 AND id='desk'", user, generation)
	makeWorker := func() string {
		worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", f.doing(f.sender))
		exec(ctx, db, "UPDATE workers SET permission='read-only' WHERE id=$1", worker)
		return worker
	}
	question := protocol.WorkerQuestionPayload{Kind: "permission", Title: "Operation", Summary: "Please review", Options: []protocol.WorkerOption{{ID: "allow", Label: "Allow"}, {ID: "deny", Label: "Deny"}}}
	noBridge := makeWorker()
	if !f.a.workerQuestion(ctx, user, "desk", generation, noBridge, "", false, &question) || !exists(ctx, db, `SELECT FROM workers w WHERE w.id=$1 AND w.status='failed' AND w.failure->>'code'='approval_unavailable'
     AND NOT EXISTS(SELECT FROM decisions WHERE target_id=w.id)`, noBridge) {
		t.Error("dead process created an actionable approval")
	}
	question.LiveRequest = id()
	for _, deadline := range []time.Time{{}, time.Now().Add(-time.Second), time.Now().Add(time.Hour)} {
		w := makeWorker()
		question.ExpiresAt = deadline
		if f.a.workerQuestion(ctx, user, "desk", generation, w, "", false, &question) || exists(ctx, db, "SELECT FROM decisions WHERE target_id=$1", w) {
			t.Error("invalid deadline created an actionable approval")
		}
	}
	active := makeWorker()
	question.ExpiresAt = time.Now().Add(500 * time.Millisecond)
	if f.a.workerQuestion(ctx, user, "desk", id(), active, "", false, &question) {
		t.Fatal("another connection opened an approval")
	}
	if !f.a.workerQuestion(ctx, user, "desk", generation, active, "", false, &question) {
		t.Fatal("live request rejected")
	}
	f.fact(`SELECT FROM decisions WHERE target_id=$1 AND status='pending' AND expires_at>now()`, active)
	a := f.a
	a.expireWorkerPermissions(ctx)
	f.fact(`SELECT FROM workers WHERE id=$1 AND status='waiting_user'`, active)
	<-time.After(time.Until(question.ExpiresAt) + 20*time.Millisecond)
	a.expireWorkerPermissions(ctx)
	a.expireWorkerPermissions(ctx)
	f.fact(`SELECT FROM workers w JOIN decisions d ON d.target_id=w.id JOIN bot_sessions s ON s.id=w.session_id
        WHERE w.id=$1 AND w.status='failed' AND w.failure->>'code'='approval_expired' AND w.pending_question_id IS NULL
        AND d.status='expired' AND NOT s.needs_you AND
        (SELECT count(*) FROM worker_commands WHERE worker_id=w.id AND command_type='worker_cancel')=1`, active)
}
