package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Verify the actual WS transport and committed PostgreSQL rows/outbox events.
// Each invocation owns an independent schema in a disposable database.
func TestWorkerLifecycleHeartbeat(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "worker_liveness_test_" + id()
	exec(ctx, admin, "CREATE SCHEMA "+schema)
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	defer db.Close()
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	user, subject, bot := id(), "worker-liveness-test", id()
	const node = "device"
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud',$2,'Cloud','cloud'),($1,'other',$2,'Other','server')", user, subject)
	seedTestHost(ctx, db, user)
	exec(ctx, db, "INSERT INTO bots(host_node_id,user_id,id,kind,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'secretary','Secretary','file','avatar.webp')", user, bot)
	p := actor{UserID: user, Subject: subject, Expires: time.Now().Add(time.Hour)}
	a := &app{db: db, root: t.TempDir(), nodes: map[string]*nodeConn{}}

	usage := make(chan deviceUsage, 4)
	a.deviceUsage = func(_ context.Context, u deviceUsage) { usage <- u }
	handlerDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		recoverHTTP(http.HandlerFunc(a.nodeSocket)).ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
	must(err)
	defer func() { ws.Close(); <-handlerDone }()
	write := func(m protocol.Message) {
		t.Helper()
		if err := ws.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	read := func(typ string) {
		t.Helper()
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil || m.Type != typ {
			t.Fatalf("expected %s: %+v %v", typ, m, err)
		}
	}
	write(protocol.Message{Type: "register", NativeExecution: true, HostProtocol: 1, UserID: user, NodeID: node, Name: "Fixture", Engines: []string{"claude"}})
	if !readHostRegistration(t, ws).SupportsWorkerUsage {
		t.Fatal("missing negotiated usage")
	}
	heartbeat := func(active *[]string) {
		t.Helper()
		write(protocol.Message{Type: "heartbeat", ActiveWorkerIDs: active})
		read("heartbeat") // ACK is after the transaction commits
	}
	newWorker := func(n string) string {
		t.Helper()
		worker := id()
		exec(ctx, db, "INSERT INTO workers(user_id,id,bot_id,node_id,engine,task) VALUES($1,$2,$3,$4,'claude','fixture')", user, worker, bot, n)
		return worker
	}
	type state struct {
		status, summary string
		updated         time.Time
	}
	get := func(w string) state {
		t.Helper()
		var s state
		must(db.QueryRowContext(ctx, "SELECT status,log_summary,updated_at FROM workers WHERE user_id=$1 AND id=$2", user, w).Scan(&s.status, &s.summary, &s.updated))
		return s
	}
	events := func(w string) int {
		t.Helper()
		var n int
		must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id=$2 AND type='worker.updated'", user, w).Scan(&n))
		return n
	}
	expect := func(w, status, summary string) {
		t.Helper()
		if s := get(w); s.status != status || s.summary != summary {
			t.Fatalf("worker %s: %+v, want %s %q", w, s, status, summary)
		}
	}
	worker, other := newWorker(node), newWorker("other")
	before, eventCount := get(worker), events(worker)
	for _, typ := range []string{"worker_log", "log"} {
		write(protocol.Message{Type: typ, WorkerID: worker, Status: "running", Log: "private command and stdout"})
	}
	heartbeat(nil)
	if get(worker) != before || events(worker) != eventCount {
		t.Fatal("legacy log mutated Worker or outbox")
	}
	write(protocol.Message{Type: protocol.WorkerRunning, WorkerID: worker, Log: "unexpected detail"})
	heartbeat(nil)
	expect(worker, "running", "")
	exec(ctx, db, "UPDATE workers SET updated_at=now()-interval '10 minutes' WHERE id IN ($1,$2)", worker, other)
	active := []string{worker, other}
	before, otherBefore := get(worker), get(other)
	heartbeat(&active)
	if now := get(worker); now.status != "running" || now.summary != "" || !now.updated.After(before.updated) {
		t.Fatal("active heartbeat did not refresh running Worker")
	}
	if get(other) != otherBefore {
		t.Fatal("active heartbeat modified another node")
	}
	// Running-state logs are ignored too, even with a valid ID.
	before, eventCount = get(worker), events(worker)
	write(protocol.Message{Type: "log", WorkerID: worker, Log: "private stderr"})
	heartbeat(nil)
	if get(worker) != before || events(worker) != eventCount {
		t.Fatal("running Worker log mutated persistence")
	}
	for _, id := range []string{other, worker} {
		write(protocol.Message{Type: "worker_usage", WorkerID: id, Usage: &protocol.WorkerUsage{Input: 30, Output: 6, Seq: 1, Final: true}})
	}
	write(protocol.Message{Type: "worker_usage", WorkerID: worker, Usage: &protocol.WorkerUsage{Input: 30, Output: 6, Seq: 1, Final: true, ResumeIndex: 1}})
	heartbeat(nil)
	select {
	case u := <-usage:
		if u.Owner != user || u.Operation != "worker:"+worker+":0" || u.Kind != "worker" || u.Input != 30 || u.Output != 6 || len(usage) != 0 {
			t.Fatal(u)
		}
	default:
		t.Fatal("missing worker usage")
	}
	write(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "succeeded", Log: "Final result"})
	heartbeat(&active)
	expect(worker, "succeeded", "Final result")
	before, eventCount = get(worker), events(worker)
	write(protocol.Message{Type: "worker_log", WorkerID: worker, Log: "late log"})
	write(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "failed", Log: "late result"})
	heartbeat(&active)
	if get(worker) != before || events(worker) != eventCount {
		t.Fatal("terminal Worker changed after completion")
	}

	for _, summary := range []string{"执行失败。沙箱仍无法启动，未创建任何文件。", "创建失败，文件未写入。", "**任务失败。** 权限审批未通过。", "**结果**：执行失败，退出码 1，未找到文件", "执行状态：失败，退出码 7"} {
		rejected := newWorker(node)
		write(protocol.Message{Type: protocol.WorkerResult, WorkerID: rejected, Status: "succeeded", Log: summary})
		heartbeat(nil)
		expect(rejected, "failed", summary)
	}

	missing := newWorker(node)
	write(protocol.Message{Type: protocol.WorkerRunning, WorkerID: missing})
	heartbeat(nil)
	empty := []string{}
	heartbeat(&empty)
	heartbeat(&empty)
	expect(missing, "running", "") // grace window protects in-flight results
	exec(ctx, db, "UPDATE workers SET updated_at=now()-interval '46 seconds' WHERE id=$1", missing)
	heartbeat(nil) // older runner omitted the active list; not an idle report
	heartbeat(&empty)
	expect(missing, "running", "") // require consecutive explicit reports
	eventCount = events(missing)
	heartbeat(&empty)
	expect(missing, "failed", "设备已不再报告该任务的状态")
	if events(missing) != eventCount+1 {
		t.Fatal("missing Worker did not emit a single committed update")
	}
	write(protocol.Message{Type: protocol.WorkerResult, WorkerID: missing, Status: "succeeded", Log: "late"})
	heartbeat(&empty)
	expect(missing, "failed", "设备已不再报告该任务的状态")

	offline := newWorker(node)
	write(protocol.Message{Type: protocol.WorkerRunning, WorkerID: offline})
	heartbeat(&[]string{offline})
	eventCount = events(offline)
	// Other frames do not extend the heartbeat lease. Send one midway through
	// the real production timeout, then receive EOF by the original deadline.
	select {
	case <-time.After(20 * time.Second):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	write(protocol.Message{Type: "worker_log", WorkerID: offline, Log: "private stdout while heartbeat lost"})
	_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("socket should close after heartbeat timeout")
	}
	select {
	case <-handlerDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	expect(offline, "failed", protocol.ExecutionFailure("disconnect_expired", 0, false).Reason)
	if events(offline) != eventCount+1 || exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online", user, node) {
		t.Fatal("heartbeat timeout did not commit offline and failed events")
	}
}
