package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

func reauditWait(t *testing.T, a *app, query string, args ...any) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for !exists(context.Background(), a.db, query, args...) {
		if time.Now().After(deadline) {
			t.Fatalf("database condition did not converge: %s %v", query, args)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func reauditOwner(t *testing.T, a *app) (actor, string) {
	t.Helper()
	user := a.initUser(context.Background(), "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	return actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}, bot
}

func reauditSocket(t *testing.T, a *app, p actor, engine string) (func(string) *websocket.Conn, func(*websocket.Conn, string)) {
	t.Helper()
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			a.nodeAuth(a.nodeSocket, nil)(w, r)
			return
		}
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	t.Cleanup(srv.Close)
	secret := strings.Repeat("n", 32)
	t.Setenv("CLOUD_NODE_SECRET", secret)
	connect := func(node string) *websocket.Conn {
		t.Helper()
		headers := http.Header{}
		if node == "cloud" {
			headers.Set("Authorization", "Bearer "+tenantNodeToken(secret, p.UserID))
		}
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), headers)
		must(err)
		must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: node, UserID: p.UserID, Name: "Device", Engines: []string{engine},
			Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
		var m protocol.Message
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		must(ws.ReadJSON(&m))
		if m.Type != "registered" {
			t.Fatal(m)
		}
		t.Cleanup(func() { ws.Close() })
		return ws
	}
	closeSocket := func(ws *websocket.Conn, node string) {
		t.Helper()
		ws.Close()
		reauditWait(t, a, "SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online)", p.UserID, node)
	}
	return connect, closeSocket
}

func readSharedDispatch(t *testing.T, ws *websocket.Conn) protocol.Message {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var m protocol.Message
		must(ws.ReadJSON(&m))
		switch m.Type {
		case "dispatch":
			return m
		case "retire_skill":
			continue
		default:
			t.Fatalf("unexpected cloud node frame %s", m.Type)
		}
	}
}

func reauditReadCommand(t *testing.T, ws *websocket.Conn, kind string) workerCommand {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var cmd workerCommand
	must(ws.ReadJSON(&cmd))
	if cmd.Type != kind || !validID.MatchString(cmd.CommandID) || !validID.MatchString(cmd.DecisionID) {
		t.Fatalf("bad wire command: %+v", cmd)
	}
	return cmd
}

func reauditHeartbeat(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	var m protocol.Message
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	must(ws.ReadJSON(&m))
	if m.Type != "heartbeat" {
		t.Fatalf("unexpected frame: %+v", m)
	}
}

func reauditInsertWorker(a *app, p actor, bot, node, engine, status, session string) string {
	worker := id()
	var sessionID any
	if session != "" {
		sessionID = session
	}
	exec(context.Background(), a.db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,local_path,status,session_id)
        VALUES($1,$2,$3,$4,$5,$6,'private task text','/tmp/reaudit',$7,$8)`, p.UserID, worker, bot, p.Subject, node, engine, status, sessionID)
	return worker
}

var reauditQuestion = protocol.WorkerQuestionPayload{Kind: "decision", Title: "是否继续", Summary: "需要确认", Options: []protocol.WorkerOption{{ID: "retry", Label: "继续", Style: "primary"}}}

func reauditAsk(t *testing.T, a *app, p actor, node, worker string) string {
	t.Helper()
	var generation string
	{
		must(a.db.QueryRow("SELECT connection_id FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node).Scan(&generation))
	}
	if !a.workerQuestion(context.Background(), p.UserID, node, generation, worker, &reauditQuestion, "previous-session") {
		t.Fatal("question rejected")
	}
	var qid string
	must(a.db.QueryRow("SELECT pending_question_id FROM workers WHERE id=$1", worker).Scan(&qid))
	return qid
}

func reauditDecide(t *testing.T, a *app, session, worker, qid, option string, code int) {
	t.Helper()
	callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/worker-decision", "answerWorkerDecision", fmt.Sprintf(`{"worker_id":%q,"question_id":%q,"option_id":%q}`, worker, qid, option), false, code)
}

func TestReauditDurableNodeACKAndTerminalResult(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	connect, closeSocket := reauditSocket(t, a, p, "codex")
	ws := connect("device")
	session := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, p.UserID, bot)
	worker := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
	qid := reauditAsk(t, a, p, "device", worker)
	reauditDecide(t, a, session, worker, qid, "retry", 200)
	// The client deliberately does not read the successful WS write.
	var command string
	must(a.db.QueryRow("SELECT id FROM worker_commands WHERE worker_id=$1 AND delivered_at IS NULL AND payload->>'command_id'=id AND payload->>'decision_id'=decision_id", worker).Scan(&command))
	closeSocket(ws, "device")
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status='running'", worker) {
		t.Fatal("unacknowledged resume failed on disconnect")
	}
	ws = connect("device")
	cmd := reauditReadCommand(t, ws, protocol.WorkerResume)
	if cmd.WorkerID != worker || cmd.CommandID != command || cmd.DecisionID != qid || cmd.Job == nil || cmd.Job.Task != "private task text" {
		t.Fatal(cmd)
	}
	// ACK from the wrong registered node or with the wrong worker must not
	// consume the original command. A heartbeat orders the WS read loop.
	other := connect("other")
	ack := func(ws *websocket.Conn, worker string) {
		must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: "worker_command_ack", WorkerID: worker}, CommandID: command, DecisionID: qid}))
		reauditHeartbeat(t, ws)
	}
	ack(other, worker)
	closeSocket(other, "other")
	ack(ws, id())
	if !exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE id=$1 AND delivered_at IS NULL AND payload<>'{}'", command) {
		t.Fatal("mismatched ACK consumed command")
	}
	ack(ws, worker)
	if !exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE id=$1 AND delivered_at IS NOT NULL AND payload='{}'", command) {
		t.Fatal("valid durable ACK did not strip payload")
	}
	// The legacy node protocol must also reject whitespace-only success.
	must(ws.WriteJSON(protocol.Message{Type: "result", WorkerID: worker, Status: "succeeded", Log: "  \n\t"}))
	reauditHeartbeat(t, ws)
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status='failed' AND log_summary='执行器未返回有效结果'", worker) ||
		exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE worker_id=$1", worker) {
		t.Fatal("empty legacy success or terminal command retained")
	}
	closeSocket(ws, "device")
}

func TestReauditCancelWorkerAndCommandCascade(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	connect, closeSocket := reauditSocket(t, a, p, "codex")
	ws := connect("device")
	session := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, p.UserID, bot)
	queued := reauditInsertWorker(a, p, bot, "device", "codex", "queued", session)
	running := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
	resumed := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
	waiting := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
	qid := reauditAsk(t, a, p, "device", resumed)
	waitingID := reauditAsk(t, a, p, "device", waiting)
	reauditDecide(t, a, session, resumed, qid, "retry", 200)
	resume := reauditReadCommand(t, ws, protocol.WorkerResume)
	if resume.WorkerID != resumed {
		t.Fatal(resume)
	}
	reauditDecide(t, a, session, resumed, qid, "cancel", 409)
	// An attempt under a mismatched owner is rejected before any write.
	bad := p
	bad.Subject = "not-the-owner"
	r := httptest.NewRequest("POST", "/", nil).WithContext(context.WithValue(ctx, contextKey{}, bad))
	r.SetPathValue("id", queued)
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(a.cancelWorker)).ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, worker := range []string{resumed, queued, running, waiting} {
		callPlatform(t, a, "POST", "/api/v1/workers/"+worker+"/cancel", "cancelWorker", "", false, 200)
		if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status='canceled' AND pending_question IS NULL AND pending_question_id IS NULL", worker) {
			t.Fatal("cancellation not committed", worker)
		}
		cmd := reauditReadCommand(t, ws, protocol.WorkerCancel)
		// Pending cancellation commands may be replayed until ACK. ACK each
		// one here so the next drain contains only the next cancellation.
		if cmd.WorkerID != worker || cmd.Path != "/tmp/reaudit" || cmd.Job != nil || cmd.Decision != nil {
			t.Fatalf("cancel payload not minimal: %+v", cmd)
		}
		var raw []byte
		must(a.db.QueryRow("SELECT payload FROM worker_commands WHERE id=$1 AND delivered_at IS NULL", cmd.CommandID).Scan(&raw))
		var fields map[string]any
		must(json.Unmarshal(raw, &fields))
		if len(fields) != 5 || strings.Contains(string(raw), "private task text") {
			t.Fatal(string(raw))
		}
		if worker != waiting {
			must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: "worker_command_ack", WorkerID: worker}, CommandID: cmd.CommandID}))
			reauditHeartbeat(t, ws)
		}
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND status='idle' AND NOT needs_you", session) ||
		!exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND question_card->'worker_decision'->>'question_id'=$2 AND card_status='canceled'", session, waitingID) ||
		!exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND question_card->'worker_decision'->>'question_id'=$2 AND card_status='confirmed'", session, qid) {
		t.Fatal("session or card state incorrect")
	}
	if exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE worker_id=$1 AND command_type='worker_resume'", resumed) {
		t.Fatal("canceled resume remains")
	}
	// Direct Worker deletion cascades a still-unacknowledged cancellation.
	exec(ctx, a.db, "DELETE FROM workers WHERE user_id=$1 AND id=$2", p.UserID, waiting)
	if exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE worker_id=$1", waiting) {
		t.Fatal("orphan command after worker deletion")
	}
	closeSocket(ws, "device")
	ws = connect("device")
	reauditHeartbeat(t, ws) // no orphan command before the heartbeat
	// Leave a second pending cancellation for a node deletion.
	orphan := reauditInsertWorker(a, p, bot, "device", "codex", "queued", "")
	callPlatform(t, a, "POST", "/api/v1/workers/"+orphan+"/cancel", "cancelWorker", "", false, 200)
	reauditReadCommand(t, ws, protocol.WorkerCancel)
	closeSocket(ws, "device")
	callPlatform(t, a, "DELETE", "/api/v1/nodes/device", "deleteNode", "", false, 204)
	if exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE user_id=$1 AND node_id='device'", p.UserID) {
		t.Fatal("orphan commands after node deletion")
	}
	// Simulate fresh login; an old-token reconnect is intentionally fenced.
	callPlatform(t, a, "POST", "/api/v1/nodes/register-device", "registerDevice", `{"node_id":"device","name":"Device","device_type":"desktop","allowed_repos":["/old"]}`, false, 200)
	ws = connect("device")
	reauditHeartbeat(t, ws)
	closeSocket(ws, "device")
	nodes := callPlatform(t, a, "GET", "/api/v1/nodes", "listAgents", "", false, 200)
	snapshot := callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 200)
	if strings.Contains(nodes.Body.String(), `"allowed_repos"`) || strings.Contains(snapshot.Body.String(), `"allowed_repos"`) {
		t.Fatal("legacy node field still exported")
	}
}

func TestReauditResumeModelAndSkillOrder(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	t.Setenv("REAUDIT_MODEL_KEY", "fixture-key")
	t.Setenv("PI_DEFAULT_MODEL", "fixture/withdrawn")
	path := filepath.Join(t.TempDir(), "models.json")
	must(os.WriteFile(path, []byte(`{"providers":{"fixture":{"baseUrl":"https://example.test/v1","apiKey":"$REAUDIT_MODEL_KEY","models":[{"id":"withdrawn","reasoning":true},{"id":"current","supportedThinkingLevels":["off","low"],"defaultThinking":"low"}]}}}`), 0600))
	t.Setenv("PI_MODELS_FILE", path)
	startTestResource(t, a)
	p, bot := reauditOwner(t, a)
	connect, closeSocket := reauditSocket(t, a, p, "pi")
	ws := connect("device")
	skillIDs := []string{id(), id()}
	slices.Sort(skillIDs)
	// Deliberately insert and mount the skills in reverse ID order.
	for i := len(skillIDs) - 1; i >= 0; i-- {
		skill := skillIDs[i]
		exec(ctx, a.db, "INSERT INTO skills(user_id,id,name,scope) VALUES($1,$2,'ordered','worker')", p.UserID, skill)
		exec(ctx, a.db, "INSERT INTO skill_versions(user_id,skill_id,version,source_type,content,content_hash) VALUES($1,$2,1,'manual','body',$3)", p.UserID, skill, digest("body"))
		exec(ctx, a.db, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3)", p.UserID, bot, skill)
	}
	session := id()
	turn := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id,status,active_turn_id) VALUES($1,$2,$3,'running',$4)", session, p.UserID, bot, turn)
	job := a.dispatch(ctx, p, bot, input{"task": mustJSON("ordered task"), "node_id": mustJSON("device"), "model": mustJSON("fixture/withdrawn"), "thinking": mustJSON("high")}, "full", "", dispatchOrigin{Session: session, Turn: turn})
	var frame protocol.Message
	must(ws.ReadJSON(&frame))
	if frame.Type != "dispatch" || frame.Job == nil || len(frame.Job.Skills) != 2 || frame.Job.Skills[0].ID != skillIDs[0] || frame.Job.Skills[1].ID != skillIDs[1] {
		t.Fatal(frame)
	}
	qid := reauditAsk(t, a, p, "device", job.ID)
	cloudSocket := connect("cloud")
	defer closeSocket(cloudSocket, "cloud")
	cloud := reauditInsertWorker(a, p, bot, "cloud", "pi", "running", session)
	exec(ctx, a.db, "UPDATE workers SET model='fixture/withdrawn',thinking='high' WHERE id=$1", cloud)
	cloudQID := reauditAsk(t, a, p, "cloud", cloud)
	var old, current string
	must(a.db.QueryRow("SELECT id FROM platform_llm_models WHERE upstream_id='withdrawn'").Scan(&old))
	must(a.db.QueryRow("SELECT id FROM platform_llm_models WHERE upstream_id='current'").Scan(&current))
	callPlatform(t, a, "DELETE", "/api/v1/admin/llm/models/"+old, "", "", true, 204)
	reauditDecide(t, a, session, job.ID, qid, "retry", 200)
	resume := reauditReadCommand(t, ws, protocol.WorkerResume)
	if resume.Job.Model != "fixture/current" || resume.Job.Thinking != "low" || len(resume.Job.Skills) != 2 || resume.Job.Skills[0].ID != skillIDs[0] || resume.Job.Skills[1].ID != skillIDs[1] {
		t.Fatal(resume)
	}
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND model='fixture/current' AND thinking='low'", job.ID) {
		t.Fatal("fallback not persisted")
	}
	reauditDecide(t, a, session, cloud, cloudQID, "retry", 200)
	actual := reauditReadCommand(t, cloudSocket, protocol.WorkerResume)
	if actual.Job.Model != "fixture/current" || actual.Job.Thinking != "low" {
		t.Fatal(actual)
	}
	must(cloudSocket.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: cloud, Status: "succeeded", Log: "cloud done"}))
	reauditWait(t, a, "SELECT 1 FROM workers WHERE id=$1 AND status='succeeded'", cloud)

	must(ws.WriteJSON(workerMessage{Message: protocol.Message{Type: "worker_command_ack", WorkerID: job.ID}, CommandID: resume.CommandID}))
	reauditHeartbeat(t, ws)
	qid = reauditAsk(t, a, p, "device", job.ID)
	callPlatform(t, a, "DELETE", "/api/v1/admin/llm/models/"+current, "", "", true, 204)
	reauditDecide(t, a, session, job.ID, qid, "retry", 503)
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status='waiting_user' AND pending_question_id=$2", job.ID, qid) {
		t.Fatal("failed fallback consumed decision")
	}
	closeSocket(ws, "device")
}

func TestReauditBaselineDurabilityAndImportMarker(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	db := a.db
	user, bot, provider := id(), id(), id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,'fixture')", user)
	exec(ctx, db, "INSERT INTO platform_llm_providers(id,slug,name,base_url) VALUES($1,'legacy','Legacy','https://example.test')", provider)
	t.Setenv("SKIFF_FORCE_IMPORT_MODELS_FILE", "false")
	startTestResource(t, a)
	exec(ctx, db, "DELETE FROM platform_llm_providers")

	exec(ctx, db, "INSERT INTO bots(user_id,id,kind,name,avatar_file_id,avatar_filename) VALUES($1,$2,'secretary','fixture','file','avatar.webp')", user, bot)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name) VALUES($1,'device','fixture','device'),($1,'cloud','fixture','cloud')", user)
	if _, err := db.Exec("INSERT INTO worker_commands(id,user_id,node_id,worker_id,command_type,payload) VALUES($1,$2,'device',$3,'worker_resume','{}')", id(), user, id()); err == nil {
		t.Fatal("orphan command accepted")
	}
	worker, cloud, resume, cancelCommand := id(), id(), id(), id()
	exec(ctx, db, "INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status) VALUES($1,$2,$3,'fixture','device','codex','fixture','running'),($1,$4,$3,'fixture','cloud','pi','fixture','running')", user, worker, bot, cloud)
	exec(ctx, db, "INSERT INTO worker_commands(id,user_id,node_id,worker_id,command_type,decision_id,payload) VALUES($1,$2,'device',$3,'worker_resume',$4,'{}'),($5,$2,'device',$3,'worker_cancel',$4,'{}')", resume, user, worker, id(), cancelCommand)
	exec(ctx, db, "UPDATE workers SET status='canceled' WHERE user_id=$1 AND id IN ($2,$3)", user, worker, cloud)
	must(migrate(db))
	if exists(ctx, db, "SELECT 1 FROM worker_commands WHERE id=$1", resume) ||
		!exists(ctx, db, "SELECT 1 FROM worker_commands WHERE id=$1 AND delivered_at IS NULL AND started_at IS NULL", cancelCommand) {
		t.Fatal("terminal cleanup did not preserve pending cancellation and durable cloud cleanup")
	}
	exec(ctx, db, "DELETE FROM workers WHERE user_id=$1 AND id=$2", user, worker)
	if exists(ctx, db, "SELECT 1 FROM worker_commands WHERE worker_id=$1", worker) {
		t.Fatal("worker command did not cascade")
	}

	path := filepath.Join(t.TempDir(), "models.json")
	must(os.WriteFile(path, []byte(`{"providers":{"legacy":{"baseUrl":"https://example.test/v1","apiKey":"$REAUDIT_MODEL_KEY","models":[{"id":"old"}]}}}`), 0600))
	t.Setenv("REAUDIT_MODEL_KEY", "fixture-key")
	t.Setenv("PI_MODELS_FILE", path)
	t.Setenv("PI_DEFAULT_MODEL", "legacy/old")
	t.Setenv("SKIFF_FORCE_IMPORT_MODELS_FILE", "false")
	startTestResource(t, a)
	if exists(ctx, db, "SELECT 1 FROM platform_llm_providers") || !exists(ctx, db, "SELECT 1 FROM platform_settings WHERE key='llm_file_imported' AND value='true'") {
		t.Fatal("withdrawn provider resurrected")
	}
	t.Setenv("SKIFF_FORCE_IMPORT_MODELS_FILE", "true")
	startTestResource(t, a)
	startTestResource(t, a)
	if !exists(ctx, db, "SELECT 1 FROM platform_llm_models WHERE upstream_id='old' AND is_default") {
		t.Fatal("explicit force import did not work")
	}
	var count int
	must(db.QueryRow("SELECT count(*) FROM platform_llm_providers").Scan(&count))
	if count != 1 {
		t.Fatal("duplicate forced import", count)
	}
}
