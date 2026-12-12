//go:build eventplatform

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	proc "os/exec"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
	"github.com/nats-io/nats.go"
)

// Use deploy/events/verify.py: it owns every container and port touched here.
func TestEventPlatformProcesses(t *testing.T) {
	env := os.Getenv
	broker := env("EVENT_TEST_BROKER")
	project := env("COMPOSE_PROJECT_NAME")
	if broker == "" || !strings.HasPrefix(project, "skiff-events-test-") {
		t.Fatal("requires the isolated event verification project")
	}
	label, err := proc.Command("docker", "inspect", "--format", `{{index .Config.Labels "com.docker.compose.project"}}/{{index .Config.Labels "com.docker.compose.service"}}`, broker).Output()
	must(err)
	if strings.TrimSpace(string(label)) != project+"/event-broker" {
		t.Fatal("unowned broker")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", env("SKIFF_TEST_DATABASE_URL"))
	must(err)
	defer db.Close()
	a := &app{db: db, root: t.TempDir(), issuer: "https://identity.test", avatars: newAvatarStore(), nodes: map[string]*nodeConn{}, calls: map[string]callContext{}}
	a.avatars.catalog = testAvatarCatalog(t)
	configureModelFixture(t, a, "http://127.0.0.1:1", "fixture-secret")
	p, ella := reauditOwner(t, a)
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, 200, map[string]string{"text": "测试答复"})
	}))
	defer rt.Close()
	address := func() string {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		must(e)
		s := l.Addr().String()
		l.Close()
		return s
	}
	coreAddr := address()
	// The application process does not inherit the event-admin credential.
	start := func(args, settings []string) func() {
		cmd := proc.Command(env("EVENT_TEST_BIN"), args...)
		cmd.Env = append([]string{"PATH=" + env("PATH"), "EVENT_NATS_URL=" + env("EVENT_TEST_NATS")}, settings...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		must(cmd.Start())
		return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	}
	startCore := func() func() {
		return start(nil, []string{"LISTEN_ADDR=" + coreAddr, "EVENT_NATS_USER=skiff-server", "EVENT_ROUTER_NATS_USER=skiff-event-router", "EVENT_ROUTER_NATS_PASSWORD=" + env("EVENT_ROUTER_PASSWORD"), "EVENT_NATS_PASSWORD=" + env("EVENT_SERVER_PASSWORD"), "DATABASE_URL=" + env("SKIFF_TEST_DATABASE_URL"), "BOT_WORKSPACES_DIR=" + a.root, "RESOURCE_SERVICE_SECRET=" + a.resource.secret, "RESOURCE_SERVICE_URL=" + a.resource.url, "IDENTITY_ISSUER=" + a.issuer, "GATEWAY_IP=127.0.0.1", "BOT_RUNTIME_URL=" + rt.URL, "BOT_RUNTIME_SECRET=" + id() + id(), "REDIS_ADDR=" + env("SKIFF_TEST_REDIS_ADDR"), "REDIS_PASSWORD=" + env("SKIFF_TEST_REDIS_PASSWORD"), "MEMORY_UPKEEP_ENABLED=false"})
	}
	eventually := func(what string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !fn() {
			if time.Now().After(deadline) {
				t.Fatal("timeout: " + what)
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	httpReady := func(method, url string, expected int) bool {
		req, _ := http.NewRequest(method, url, nil)
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			return false
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode == expected
	}
	nc, err := nats.Connect(env("EVENT_TEST_NATS"), nats.UserInfo("event-admin", env("EVENT_ADMIN_PASSWORD")), nats.CustomInboxPrefix("_INBOX.event-admin"), nats.MaxReconnects(-1), nats.ReconnectWait(100*time.Millisecond))
	must(err)
	defer nc.Close()
	js, err := nc.JetStream()
	must(err)
	config, err := js.ConsumerInfo(eventStream, eventDurable)
	must(err)
	must(js.DeleteConsumer(eventStream, eventDurable))
	stopCore := startCore()
	defer func() { stopCore() }()
	eventually("core listening", func() bool {
		return httpReady("GET", "http://"+coreAddr+"/healthz", 503) || httpReady("GET", "http://"+coreAddr+"/healthz", 200)
	})
	t1, err := db.Begin()
	must(err)
	enqueueDeviceEvent(ctx, t1, p.UserID, "cloud", "device.online")
	if !exists(ctx, t1, "SELECT FROM domain_event_outbox") {
		t.Fatal("expected transactional outbox")
	}
	must(t1.Rollback())
	time.Sleep(500 * time.Millisecond)
	info, err := js.StreamInfo(eventStream)
	must(err)
	if info.State.Msgs != 0 || exists(ctx, db, "SELECT FROM domain_event_outbox") {
		t.Fatal("rollback escaped transaction")
	}
	t.Log("PASS rollback: 0 outbox rows, 0 stream messages")
	headers := http.Header{}
	for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": "nodeSocket", "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": p.Subject, "X-User-Token-Expires-At": p.Expires.Format(time.RFC3339), "X-Gateway-Issuer": a.issuer} {
		headers.Set(k, v)
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+coreAddr+"/ws/node", headers)
	must(err)
	defer ws.Close()
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Available: true}}
	must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: "desktop-fixture", UserID: p.UserID, Name: "桌面测试", OSVersion: "test", AgentProbes: &probes, Engines: []string{"codex"}, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
	var frame protocol.Message
	must(ws.ReadJSON(&frame))
	if frame.Type != "registered" {
		t.Fatal("device registration failed")
	}
	fact := func(name, query string, args ...any) {
		t.Helper()
		eventually(name, func() bool { return exists(ctx, db, query, args...) })
	}
	fact("router offline / published device event", "SELECT FROM domain_event_outbox WHERE event_type='device.joined' AND published_at IS NOT NULL")
	if exists(ctx, db, `SELECT FROM domain_event_inbox UNION ALL SELECT FROM session_messages WHERE id<>$1
		UNION ALL SELECT FROM bot_sessions WHERE id NOT IN (SELECT session_id FROM session_messages WHERE id=$1)`, welcomeMessageID(p.UserID)) {
		t.Fatal("core bypassed broker")
	}
	_, err = js.AddConsumer(eventStream, &config.Config)
	must(err)
	deviceReply := `SELECT FROM bot_sessions s JOIN session_messages m ON s.id=m.session_id WHERE s.bot_id=$1 AND s.title='欢迎使用派派协作' AND m.role='assistant' AND m.content='测试答复'`
	fact("desktop wake", deviceReply, ella)
	t.Log("PASS real desktop registration -> PubAck while router offline -> Ella default subscription and reply")
	session := a.createChatSession(ctx, db, p, ella, "设备任务")
	worker := id()
	exec(ctx, db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,session_id,status) VALUES($1,$2,$3,$4,'desktop-fixture','codex','验收',$5,'running')`, p.UserID, worker, ella, p.Subject, session)
	fact("dispatch delivered", `SELECT FROM domain_event_inbox WHERE subject='skiff.events.worker.dispatched'`)
	must(proc.Command("docker", "stop", "-t", "1", broker).Run())
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "succeeded", Log: strings.Repeat("结果", 1000)}))
	fact("broker outage -> retry", `SELECT FROM domain_event_outbox WHERE event_type='worker.succeeded' AND published_at IS NULL AND attempts>0 AND last_error IS NOT NULL`)
	if exists(ctx, db, `SELECT FROM session_messages WHERE session_id=$1 AND role='assistant'`, session) {
		t.Fatal("terminal reply bypassed broker")
	}
	must(proc.Command("docker", "start", broker).Run())
	fact("broker restored", `SELECT FROM domain_event_outbox WHERE event_type='worker.succeeded' AND published_at IS NOT NULL AND attempts>=2 AND last_error IS NULL`)
	reply := `SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' HAVING count(*)=1 AND bool_and(content='测试答复')`
	fact("one reply from original Pai", reply, session)
	t.Log("PASS socket Worker result -> retry during broker outage -> consumer reconnect -> original session, exactly one short model reply")
	// Replay every retained message into the same durable (test project only).
	// This forces actual duplicate deliveries independent of the 120s publish fence.
	must(ws.Close())
	fact("disconnect fact", `SELECT FROM domain_event_inbox WHERE subject='skiff.events.device.offline'`)
	stopCore()
	consumer, err := js.ConsumerInfo(eventStream, eventDurable)
	must(err)
	must(js.DeleteConsumer(eventStream, eventDurable))
	_, err = js.AddConsumer(eventStream, &consumer.Config)
	must(err)
	stopCore = startCore()
	info, err = js.StreamInfo(eventStream)
	must(err)
	eventually("ACK replay", func() bool {
		c, e := js.ConsumerInfo(eventStream, eventDurable)
		return e == nil && c.AckFloor.Stream == info.State.LastSeq
	})
	fact("inbox dedupe", `SELECT FROM domain_event_inbox HAVING count(*)=$1`, info.State.Msgs)
	fact("no repeated worker reply", reply, session)
	fact("no duplicate device conversation", `SELECT FROM bot_sessions WHERE bot_id=$1 AND id<>$2 HAVING count(*)=1`, ella, session)
	fact("all published", `SELECT 1 WHERE NOT EXISTS(SELECT FROM domain_event_outbox WHERE published_at IS NULL) AND NOT EXISTS(SELECT FROM worker_completion_listeners)`)
	t.Logf("PASS %d stored facts replayed and ACKed; one Inbox per ID; no duplicate sessions or replies", info.State.Msgs)
}
