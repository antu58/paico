package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
	"github.com/gorilla/websocket"
)

type firstResult struct {
	Status   int
	Bot      struct{ ID, Name string }
	Session  string `json:"session_id"`
	First    string `json:"first_bot_id"`
	Code     string
	Replayed bool
}

func checkHostProjection(t *testing.T, f *agentProbeFixture) {
	t.Helper()
	get := func(path, op string) any {
		w := f.call(f.p.Subject, "GET", path, op, "")
		assertProbeHTTP(t, w, 200, "")
		var v any
		must(json.Unmarshal(w.Body.Bytes(), &v))
		return v
	}
	full := get("/workspace", "workspaceSnapshot").(map[string]any)
	delta := get("/workspace/delta?domains=nodes&since="+full["cursor"].(string), "workspaceDelta").(map[string]any)
	for _, v := range []map[string]any{full, delta} {
		if v["host_schema_version"] != float64(1) || v["onboarding"] == nil || v["bots"] == nil {
			t.Fatal("missing group")
		}
	}
	for source, rows := range map[string][]any{"workspace": full["nodes"].([]any), "delta": delta["nodes"].([]any), "hosts_only": get("/nodes?hosts_only=true", "listAgents").([]any), "detail": {get("/nodes/H1", "getNode"), get("/nodes/E2", "getNode")}} {
		seen := map[string]bool{}
		for _, raw := range rows {
			row := raw.(map[string]any)
			key := row["node_id"].(string)
			if key != "E2" && key != "H1" {
				t.Fatalf("%s extra node", source)
			}
			seen[key] = true
			revision, _ := row["host_revision"].(string)
			if row["host_protocol"] != float64(1) || row["owned"] != true || row["host_attached"] != true || row["host_ready"] != true || revision == "" {
				t.Fatalf("%s %s host projection incomplete", source, key)
			}
			caps, _ := row["capabilities"].(map[string]any)
			for _, cap := range []string{"chat", "memory_read", "worker", "manage_cli", "probe_agents", "configure_agents", "configure_chat", "move"} {
				if caps[cap] != (cap != "move") {
					t.Fatalf("%s %s missing/wrong %s", source, key, cap)
				}
			}
		}
		if len(seen) != 2 {
			t.Fatalf("%s missing node", source)
		}
	}
	t.Log("workspace, delta, hosts_only, detail: both owned v1 nodes, all nine capability flags")
}
func TestHostFirstLostHeaders(t *testing.T) { hostLoop(t, true) }
func TestHostLoop(t *testing.T) {
	// Count only the scripted turns, independent of the local upkeep hour.
	t.Setenv("MEMORY_UPKEEP_ENABLED", "false")
	hostLoop(t, false)
}
func hostLoop(t *testing.T, drop bool) {
	ctx := t.Context()
	a := platformTestApp(t)

	a.gatewayIP = "127.0.0.1"
	a.liveBus = &eventbus.Memory{}
	p := actor{Subject: "host-test", UserID: a.initUser(ctx, "host-test"), Expires: time.Now().Add(time.Hour)}
	f := &agentProbeFixture{t: t, a: a, p: p, h: a.handler(), version: currentTestNode}
	api := foregroundTestAPI{t: t, a: a, p: p}
	if exists(ctx, a.db, "SELECT FROM bots WHERE user_id=$1 UNION ALL SELECT FROM agent_nodes WHERE user_id=$1", p.UserID) {
		t.Fatal("login created resources")
	}
	snapshot := func() map[string]any { return api.call(a.workspaceSnapshot, "GET", "", "", "", 200) }
	if snapshot()["onboarding"].(map[string]any)["stage"] != "host_required" {
		t.Fatal("missing setup")
	}
	var attempts atomic.Int32
	var lost = make(chan firstResult, 1)
	barrier := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/bots/first" {
			n := attempts.Add(1)
			if drop && n == 1 {
				rec := httptest.NewRecorder()
				f.h.ServeHTTP(rec, r)
				var b firstResult
				must(json.Unmarshal(rec.Body.Bytes(), &b))
				b.Status = rec.Code
				lost <- b
				panic(http.ErrAbortHandler) // committed, no headers on wire
			}
			if !drop && n <= 4 {
				if n == 4 {
					close(barrier)
				}
				select {
				case <-barrier:
				case <-time.After(4 * time.Second):
					panic(http.ErrAbortHandler)
				}
			}
		}
		f.h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	jobs := make(chan protocol.Job, 2)
	started := make(chan protocol.Message, 12)
	var starts, invalidations atomic.Int32
	var invalidatedSession atomic.Value
	var timeout atomic.Bool
	var h1 *host.Connection
	canceled := make(chan string, 4)
	rt := host.Runtime{Invalidate: func(bot, session string) {
		if bot != "" {
			invalidations.Add(1)
			invalidatedSession.Store(session)
		}
	}, Ready: func(e protocol.TurnEngine) bool { return e.Engine == "" || e.Engine == "claude" }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		starts.Add(1)
		stream("partial")
		if strings.Contains(string(d.Input), "hold") {
			<-ctx.Done()
			canceled <- d.MessageID
			return "", ctx.Err()
		}
		if strings.Contains(string(d.Input), "create on E2") {
			for _, name := range []string{"list_skills", "list_mcp_servers"} {
				v, e := tool(protocol.ToolCallPayload{Tool: name, OperationID: digest(name + d.MessageID), Args: json.RawMessage(`{}`)})
				if e != nil || !v.OK || !strings.Contains(string(v.Result), "items") {
					return "", errors.New("missing owner tools")
				}
			}
			v, e := tool(protocol.ToolCallPayload{Tool: "create_pai", OperationID: digest(d.MessageID), Args: json.RawMessage(`{"name":"小乔","summary":"翻译","persona":"双语","host_node_id":"E2"}`)})
			if e != nil || !v.OK {
				return "", errors.New("creation denied")
			}
		}
		if strings.Contains(string(d.Input), "dispatch") {
			if page != "" || !strings.Contains(d.MemoryRules, "偏好") {
				return "", errors.New("unexpected memory injection")
			}
			hit, e := tool(protocol.ToolCallPayload{Tool: "read_memory_index", OperationID: digest("memory:" + d.MessageID), Args: json.RawMessage(`{"query":"周报"}`)})
			if e != nil || !hit.OK || !strings.Contains(string(hit.Result), "中文周报") {
				return "", errors.New("prior preference unavailable")
			}
			host.ReportDiscovery(ctx, digest("find:"+d.MessageID))
			list, e := tool(protocol.ToolCallPayload{Tool: "lookup_nodes", OperationID: digest("devices:" + d.MessageID), Args: json.RawMessage(`{}`), UserMessage: "我来查看设备。"})
			if e != nil || !list.OK {
				return "", errors.New("devices unavailable")
			}
			v, e := tool(protocol.ToolCallPayload{Tool: "dispatch_worker", OperationID: digest(d.MessageID), Args: json.RawMessage(`{"node_id":"E2","task":"check files"}`)})
			if e != nil || !v.OK {
				return "", errors.New("dispatch failed")
			}
		}
		if d.MemoryMode == "read_write" {
			if out, e := tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: json.RawMessage(`{"fact":"中文周报"}`)}); e != nil || !out.OK {
				return "", errors.New("memory denied")
			}
		}
		return "completed", nil
	}}
	connect := func(node string) func() {
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1)+"/ws/node", f.headers(p.Subject, "nodeSocket"))
		must(err)
		c := host.NewConnection(ws, p.UserID, node)
		if node == "H1" {
			h1 = c
		}
		probes := []protocol.AgentProbeStatus{{Engine: "claude", Found: true, Runnable: true, Available: true, Managed: true, SupportsChat: true, Status: "ready", Version: "2.1.1"}}
		must(c.Send(protocol.Message{Type: "register", NativeExecution: true, NodeVersion: f.version, UserID: p.UserID, NodeID: node, Name: node, HostProtocol: 1, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}}))
		r := readAgentProbeFrame(t, ws)
		if r.Type != "registered" || r.HostProtocol != 1 {
			t.Fatal("negotiation")
		}
		child, cancel := context.WithCancel(ctx)
		k, err := host.NewKernel(child, root, srv.URL, p.UserID, node, r.ConnectionID, rt, c.Send)
		must(err)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer k.Close()
			_ = c.Run(child, host.Loop{Load: idleHostLoad, Handle: func(m protocol.Message) bool {
				if m.Type == protocol.TurnOffer && timeout.Load() {
					return true
				}
				if m.Type == protocol.TurnStart {
					started <- m
				}
				return k.Handle(m)
			}, Dispatch: func(j protocol.Job) { jobs <- j }})
		}()
		stop := sync.OnceFunc(func() {
			cancel()
			c.Close()
			<-done
			queueEventually(t, func() bool {
				return !exists(context.Background(), a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online AND connection_id=$3", p.UserID, node, r.ConnectionID)
			})
		})
		t.Cleanup(stop)
		queueEventually(t, func() bool {
			h := a.hosts(ctx, a.db, p)[node]
			return h != nil && (h.project().Ready || h.project().AllAgentsDisabled && h.RuntimeReady) && h.project().Configured
		})
		return stop
	}
	disconnect := connect("H1")
	connect("E2")
	o := snapshot()["onboarding"].(map[string]any)
	if o["stage"] != "first_pai_required" || o["can_create_first"] != true {
		t.Fatal(o)
	}
	assertProbeHTTP(t, f.call(p.Subject, "PATCH", "/nodes/E2", "updateNode", `{"default_worker_engine":"claude"}`), 200, "")
	const intent = `{"host_node_id":"H1","name":"小禾"}`
	const other = `{"name":"另一位","host_node_id":"H1"}`
	post := func(body string) (b firstResult) {
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		r, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/v1/bots/first", strings.NewReader(body))
		must(err)
		r.Header = f.headers(p.Subject, "createFirstPai")
		r.Header.Set("X-Skiff-Node-Id", "phone")
		resp, err := client.Do(r)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		must(json.NewDecoder(resp.Body).Decode(&b))
		b.Status = resp.StatusCode
		return
	}
	var winner firstResult
	var replay, conflict []firstResult
	if drop {
		if post(intent).Status != 0 {
			t.Fatal("response headers reached caller")
		}
		select {
		case winner = <-lost:
		case <-time.After(time.Second):
			t.Fatal("request did not commit")
		}
		replay = append(replay, post(intent))
		conflict = append(conflict, post(other))
	} else {
		results := make(chan firstResult, 4)
		for _, body := range []string{intent, intent, other, other} {
			go func() { results <- post(body) }()
		}
		for range 4 {
			b := <-results
			switch b.Status {
			case 201:
				winner = b
			case 200:
				replay = append(replay, b)
			case 409:
				conflict = append(conflict, b)
			default:
				t.Fatalf("first %+v", b)
			}
		}
	}
	bot, session := winner.Bot.ID, winner.Session
	if winner.Status != 201 || winner.Replayed || bot == "" || session == "" || len(replay) != 1 || len(conflict) != map[bool]int{true: 1, false: 2}[drop] || replay[0].Status != 200 || !replay[0].Replayed || replay[0].Bot.ID != bot || replay[0].Session != session {
		t.Fatalf("first %+v replay %+v conflict %+v", winner, replay, conflict)
	}
	for _, v := range conflict {
		if v.Status != 409 || v.Code != "FIRST_PAI_EXISTS" || v.First != bot {
			t.Fatal(v)
		}
	}
	if !exists(ctx, a.db, `SELECT WHERE (SELECT count(*) FROM bots WHERE user_id=$1)=1 AND (SELECT count(*) FROM bot_sessions WHERE user_id=$1)=1 AND (SELECT count(*) FROM session_messages WHERE session_id=$2)=1 AND (SELECT count(*) FROM session_intent_receipts WHERE user_id=$1 AND scope='first-pai')=1`, p.UserID, session) {
		t.Fatal("non-atomic first Pai")
	}
	t.Logf("first: dropped_headers=%t posts=%d created=1 replay=%d conflict=%d welcome=1", drop, attempts.Load(), len(replay), len(conflict))
	if drop {
		return
	}
	original := intent
	if winner.Bot.Name != "小禾" {
		original = other
	}
	api.bot, api.session = bot, session
	queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["online"] == true })
	if _, err := os.Stat(filepath.Join(a.root, p.UserID, "bots", bot)); !os.IsNotExist(err) {
		t.Fatal("Core created a primary")
	}
	checkHostProjection(t, f)
	memoryDate := func() any {
		for _, v := range snapshot()["bots"].([]any) {
			row := v.(map[string]any)
			if row["id"] == bot {
				at, ok := row["memory_updated_at"]
				if !ok {
					t.Fatal("missing memory_updated_at")
				}
				return at
			}
		}
		t.Fatal("missing Pai")
		return nil
	}
	if memoryDate() != nil {
		t.Fatal("new Pai reported memory")
	}
	patch := func(body, epoch, rev string, status int, code string) {
		req := httptest.NewRequest("PATCH", "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, contextKey{}, p))
		req.SetPathValue("id", bot)
		req.Header.Set("X-Pai-Host-Epoch", epoch)
		req.Header.Set("X-Pai-Host-Revision", rev)
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") })).ServeHTTP(w, req)
		assertProbeHTTP(t, w, status, code)
	}
	revision := a.hosts(ctx, a.db, p)["H1"].project().Revision
	patch(`{"host_node_id":"E2"}`, "1", revision, 409, "HOST_MOVE_REQUIRED")
	patch(`{"chat":null}`, "2", revision, 409, "HOST_CHANGED")
	patch(`{"chat":null}`, "1", "stale", 409, "HOST_CHANGED")
	patch(`{"chat":{"engine":"claude","model":"gone"}}`, "1", revision, 409, "HOST_MODEL_UNAVAILABLE")
	patch(`{"chat":{"engine":"claude"}}`, "1", revision, 200, "")
	patch(`{"chat":null}`, "1", revision, 200, "")
	queueEventually(t, func() bool { return invalidations.Load() == 2 })
	idle := a.createChatSession(ctx, a.db, p, bot, "idle")
	api.call(a.deleteChatSession, "DELETE", idle, "", "", 204)
	queueEventually(t, func() bool { return invalidatedSession.Load() == idle })
	assertProbeHTTP(t, f.call(p.Subject, "DELETE", "/nodes/H1", "deleteNode", ""), 409, "HOST_IN_USE")
	hub := &notification.Hub{}
	go hub.Run(ctx, a.liveBus)
	queueEventually(t, hub.Ready)
	service := notification.Service{Hub: hub, Heartbeat: time.Second, MaxLifetime: time.Minute, Authenticate: func(*http.Request) (string, time.Time, bool) { return p.UserID, p.Expires, true }}
	streamServer := httptest.NewServer(service.Handler())
	defer streamServer.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", streamServer.URL+"/notifications/stream", nil)
	must(err)
	req.Header.Set("X-Skiff-Notification-Features", "chat-stream-v1")
	client := http.Client{Timeout: 15 * time.Second}
	response, err := client.Do(req)
	must(err)
	defer response.Body.Close()
	events := bufio.NewScanner(response.Body)
	var agent string
	must(a.db.QueryRow(`SELECT id FROM node_agents WHERE node_id='H1'`).Scan(&agent))
	disable := func(status int, code string) {
		assertProbeHTTP(t, f.call(p.Subject, "PATCH", "/nodes/H1/agents/"+agent, "updateNodeAgent", `{"enabled":false}`), status, code)
	}
	send := func(msg string, status int) map[string]any {
		return api.call(a.plainChat, "POST", bot, string(mustJSON(map[string]string{"session_id": session, "client_message_id": msg, "message": msg})), "", status)
	}
	send("create on E2", 202)
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json#>>'{card,description}' LIKE '%E2'`, session)
	})
	var approval, task, activity string
	must(a.db.QueryRow("SELECT target_id,task_id,id FROM decisions WHERE session_id=$1 AND status='pending'", session).Scan(&approval, &task, &activity))
	cf := collaborationFixture{a: a, ctx: ctx, p: p, origin: session}
	cf.answerReview(approval, task, activity, "allow")
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT FROM bots WHERE host_node_id='E2' AND name='小乔' AND EXISTS (SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL)`, session)
	})
	<-started
	ack := send("dispatch 中文周报", 202)
	select {
	case j := <-jobs:
		if j.NodeID != "E2" || j.BotID != bot || j.TaskID == "" {
			t.Fatal("wrong worker target")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("cross node dispatch timed out")
	}
	dispatched := <-started
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT FROM session_messages prefix
			JOIN session_messages steps USING(session_id) JOIN session_messages text USING(session_id)
			JOIN session_messages card USING(session_id)
			WHERE prefix.session_id=$1 AND prefix.queue_input->>'activity_turn_id'=$2 AND prefix.content='partial'
			AND steps.queue_input->>'activity_turn_id'=$2 AND jsonb_array_length(steps.queue_input->'tool_steps')=3
			AND steps.queue_input#>>'{tool_steps,-1,status}'='succeeded' AND steps.role='system'
			AND text.queue_input->>'activity_turn_id'=$2 AND text.content='我来查看设备。'
			AND card.queue_input->>'activity_turn_id'=$2 AND card.queue_input ? 'device_dispatch'
			AND prefix.position<steps.position AND steps.position<text.position AND text.position<card.position`, session, dispatched.TurnID)
	})
	if exists(ctx, a.db, "SELECT FROM pg_tables WHERE schemaname=current_schema() AND tablename IN ('memory_revisions','bot_memory_events','bot_memory_save_requests')") {
		t.Fatal("memory copied")
	}
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT FROM session_messages WHERE session_id=$1 AND role='system' AND queue_input->'memory_update'='{"added":1,"edited":0,"removed":0}'`, session)
	})
	seen := map[string]bool{}
	for events.Scan() {
		line := events.Text()
		if strings.HasPrefix(line, "event: ") {
			seen[strings.TrimPrefix(line, "event: ")] = true
		}
		if seen["bot.memory.changed"] {
			t.Fatal("duplicate memory event")
		}
		if seen["chat.stream.end"] {
			break
		}
	}
	response.Body.Close()
	at, _ := memoryDate().(string)
	if _, e := time.Parse(time.RFC3339Nano, at); e != nil || a.hostBot(ctx, a.db, p, bot)["memory_updated_at"] != at {
		t.Fatal("memory timestamp unavailable")
	}
	if !exists(ctx, a.db, `SELECT FROM event_outbox WHERE user_id=$1 AND resource_id=$2 AND type='bot.updated' AND occurred_at>=$3`, p.UserID, bot, at) {
		t.Fatal("memory timestamp not invalidated")
	}
	if !seen["ready"] || !seen["chat.stream.start"] || !seen["chat.stream.end"] {
		t.Fatalf("missing SSE: %v", seen)
	}
	dir := filepath.Join(root, "hosts", digest(srv.URL+"\x00"+p.UserID+"\x00H1"), bot)
	if page, err := os.ReadFile(filepath.Join(dir, "MEMORY.md")); err != nil || !strings.Contains(string(page), "中文周报") {
		t.Fatal("chat did not commit the local fact", err)
	}
	execAgent := one(ctx, a.db, "SELECT id FROM node_agents WHERE node_id='E2'")
	var row input
	must(json.Unmarshal(execAgent, &row))
	assertProbeHTTP(t, f.call(p.Subject, "PATCH", "/nodes/E2/agents/"+row.str("id"), "updateNodeAgent", `{"enabled":false}`), 409, "ACTIVE_WORKERS_EXIST")
	send("hold", 202)
	var active protocol.Message
	select {
	case active = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no start")
	}
	disable(409, "ACTIVE_TURNS_EXIST")
	queueEventually(t, func() bool {
		s := a.chatStreams.get(p.UserID, session, active.TurnID)
		if s == nil {
			return false
		}
		snap, ok := s.activeSnapshot()
		return ok && snap.Text != nil && *snap.Text == "partial"
	})
	timeout.Store(true)
	denied := api.call(a.plainChat, "POST", bot, string(mustJSON(map[string]string{"message": "interrupt", "delivery": "interrupt", "client_message_id": "timeout", "session_id": session})), "", 504)
	if denied["accepted"] != false || denied["code"] != "HOST_TIMEOUT" || !exists(ctx, a.db, `SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2`, session, active.TurnID) {
		t.Fatal("timeout interrupted old turn")
	}
	timeout.Store(false)
	wrong := active
	wrong.ConnectionID = id()
	injected := protocol.ToolCallPayload{OperationID: digest(id()), Tool: "dispatch_worker", Args: mustJSON(map[string]string{"node_id": "E2", "task": "denied"})}
	must(h1.Send(hostEnvelope(protocol.HostToolCall, wrong, injected)))
	wrong = active
	wrong.HostEpoch++
	must(h1.Send(hostEnvelope(protocol.HostToolCall, wrong, injected)))
	stale := "stale"
	must(h1.Send(hostEnvelope(protocol.TurnFinish, wrong, protocol.TurnFinishPayload{Seq: 9, Status: "succeeded", Text: &stale})))
	for _, seq := range []int64{3, 2, 1} {
		must(h1.Send(hostEnvelope(protocol.TurnStream, active, protocol.TurnStreamPayload{Seq: seq, Delta: &stale})))
	}
	// The next heartbeat is ordered after the suspect frames on this socket.
	must(h1.Send(protocol.Message{Type: "heartbeat", OSVersion: "frame-barrier"}))
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT FROM agent_nodes WHERE user_id=$1 AND id='H1' AND os_version='frame-barrier'`, p.UserID)
	})
	live := a.chatStreams.get(p.UserID, session, active.TurnID)
	if live == nil {
		t.Fatal("stale finish")
	}
	if snap, ok := live.activeSnapshot(); !ok || snap.Text == nil || *snap.Text != "partial" {
		t.Fatal("gap spliced")
	}
	replacement := "snapshot"
	must(h1.Send(hostEnvelope(protocol.TurnStream, active, protocol.TurnStreamPayload{Seq: 4, Text: &replacement})))
	queueEventually(t, func() bool { v, ok := live.activeSnapshot(); return ok && v.Text != nil && *v.Text == replacement })
	if !exists(ctx, a.db, "SELECT FROM workers HAVING count(*)=1") {
		t.Fatal("wrong generation tool")
	}
	api.call(a.stopChatSession, "POST", session, string(mustJSON(map[string]string{"turn_id": active.TurnID})), "", 200)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("missing host cancel")
	}
	send("hold2", 202)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no new turn")
	}
	if v := send("queued", 202); v["queued"] != true {
		t.Fatal(v)
	}
	disconnect()
	queueEventually(t, func() bool {
		return exists(ctx, a.db, "SELECT FROM session_messages WHERE session_id=$1 AND content='queued' AND status='failed'", session)
	})
	if v := send("dispatch 中文周报", 202); v["message_id"] != ack["message_id"] {
		t.Fatal("lost ack")
	}
	attachment := id()
	exec(ctx, a.db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind) VALUES($1,$2,$3,$4,$5,$6,$7,'a.png','image/png',10,'image')`, attachment, p.UserID, bot, session, id(), id(), id())
	counts := func() string {
		return string(one(ctx, a.db, `SELECT (SELECT count(*) FROM session_messages) messages,(SELECT count(*) FROM bot_sessions) sessions,(SELECT count(*) FROM session_intent_receipts) receipts,(SELECT count(*) FROM items) tasks,(SELECT count(*) FROM session_attachments WHERE message_id IS NOT NULL) bound`))
	}
	before := counts()
	for _, input := range []map[string]any{{"session_id": session, "delivery": "interrupt", "attachment_ids": []string{attachment}}, {"new_session_id": id()}, {"session_id": session, "quoted_message_id": id()}} {
		input["client_message_id"], input["message"] = id(), "offline"
		v := api.call(a.plainChat, "POST", bot, string(mustJSON(input)), "", 409)
		if v["code"] != "PAI_HOST_OFFLINE" || v["accepted"] != false {
			t.Fatal(v)
		}
	}
	if v := send("offline", 409); v["accepted"] != false || v["code"] != "PAI_HOST_OFFLINE" {
		t.Fatal(v)
	}
	if before != counts() {
		t.Fatal("offline side effect")
	}
	if memoryDate() != at {
		t.Fatal("offline changed the committed timestamp")
	}
	if replay := f.call(p.Subject, "POST", "/bots/first", "createFirstPai", original); replay.Code != 200 || !strings.Contains(replay.Body.String(), `"replayed":true`) {
		t.Fatal("missing replay")
	}
	patch(`{"chat":null}`, "1", revision, 409, "PAI_HOST_OFFLINE")
	if snapshot()["onboarding"].(map[string]any)["stage"] != "complete" {
		t.Fatal("offline onboarding regression")
	}
	// Seed a note only on the disconnected device. It has never been a chat message.
	marker := "private-" + id()
	entry := "m_" + id()[:12]
	fpage, err := os.OpenFile(filepath.Join(dir, "MEMORY.md"), os.O_APPEND|os.O_WRONLY, 0600)
	must(err)
	_, err = fpage.WriteString("- [" + entry + "] 2026-12-24 " + marker + "\n")
	must(err)
	must(fpage.Close())
	disconnectAgain := connect("H1")
	queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["online"] == true })
	hostRead(t, a)(p, "bots/"+bot+"/memory?entry_id="+entry, http.StatusNotFound)
	if strings.Contains(string(mustJSON(snapshot())), marker) || exists(ctx, a.db, `SELECT FROM session_messages WHERE content LIKE '%'||$1||'%' UNION ALL SELECT FROM event_outbox WHERE payload::text LIKE '%'||$1||'%'`, marker) {
		t.Fatal("local memory copied to Core")
	}
	if _, err := os.Stat(filepath.Join(a.root, p.UserID, "bots", bot)); !os.IsNotExist(err) {
		t.Fatal("Core materialized host files")
	}
	if starts.Load() != 4 {
		t.Fatal("replayed after disconnect")
	}
	var failed string
	must(a.db.QueryRow("SELECT id FROM session_messages WHERE session_id=$1 AND content='queued' AND status='failed'", session).Scan(&failed))
	api.call(a.retryChatSession, "POST", session, string(mustJSON(map[string]string{"message_id": failed})), "", 202)
	queueEventually(t, func() bool {
		return starts.Load() == 5 && exists(ctx, a.db, `SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL`, session)
	})
	skill := a.createSkill(ctx, p, id(), input{"name": jsonString("large"), "content": jsonString(strings.Repeat("x", 300<<10))})
	a.setBotSkill(ctx, p, bot, skill, true)
	send("large skill", 202)
	queueEventually(t, func() bool {
		return starts.Load() == 6 && exists(ctx, a.db, `SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL`, session)
	})
	a.setBotSkill(ctx, p, bot, skill, false)
	disable(200, "")
	if a.hostBot(ctx, a.db, p, bot)["availability"] != "agent_unavailable" || snapshot()["onboarding"].(map[string]any)["stage"] != "complete" {
		t.Fatal("removed history")
	}
	if memoryDate() == nil {
		t.Fatal("disabling the last agent hid the timestamp")
	}
	disconnectAgain()
	connect("H1")
	if !exists(ctx, a.db, `SELECT FROM node_agents WHERE node_id='H1' AND NOT enabled`) {
		t.Fatal("re-enabled disabled Agent")
	}
}
