package main

import (
	"database/sql"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"strconv"
	"strings"
	"testing"
)

func TestFastDeviceReceipt(t *testing.T) {
	for _, mode := range []string{"step", "stream"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			connect, disconnect := reauditSocket(t, f.a, f.p, "codex")
			ws := connect("test-device")
			defer disconnect(ws, "test-device")
			m, next := f.startOwnerTurn("inspect fixture")
			body := "starting inspection"
			history := func() string { raw, _ := historyPage(f.ctx, f.a.db, f.p.UserID, f.origin, 50); return string(raw) }
			late := "still waiting"
			frame := map[string]any{"seq": 1, "text": body}
			if mode == "step" {
				frame["step_id"] = digest("inspect")
			}
			must(m.send(hostEnvelope(protocol.TurnStream, m.Message, frame)))
			if mode == "stream" {
				api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
				api.waitPartial(m.TurnID, body)
			}
			tool := protocol.ToolCallPayload{OperationID: digest(id()), Tool: "dispatch_worker", Args: mustJSON(map[string]string{"node_id": "test-device", "task": "inspect fixture"})}
			must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, tool)))
			var result protocol.ToolResultPayload
			must(json.Unmarshal(next(protocol.HostToolResult).Payload, &result))
			if !result.OK {
				t.Fatal("dispatch rejected")
			}
			worker := readSharedDispatch(t, ws).Job.ID
			exec(f.ctx, f.a.db, "UPDATE workers SET status='failed' WHERE id=$1", worker)
			f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND kind='receipt'", worker)
			final := late
			if mode == "stream" {
				final = body
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 2, Status: "succeeded", Text: &final})))
			next(protocol.TurnCommitted)
			var card string
			must(f.a.db.QueryRow("SELECT card.id"+dispatchCard, m.SessionID, m.TurnID).Scan(&card))
			h := history()
			if strings.Contains(h, body) || strings.Contains(h, late) || !strings.Contains(h, card) {
				t.Fatal("missing dispatch or stale progress")
			}
		})
	}
}

// The two WebSocket peers provide input only. Core dispatches, receives the
// results, groups them and issues the continuation through the normal lease.
func dispatchPair(t *testing.T, f *collaborationFixture, m hostPacket, next func(string) hostPacket) hostPacket {
	t.Helper()
	connect, _ := reauditSocket(t, f.a, f.p, "codex")
	left, right := connect("device-a"), connect("device-b")
	task := id()
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'检查两项',$3,$4,'doing')", f.p.UserID, task, f.bots[0], f.origin)
	body := "开始检查"
	must(m.send(hostEnvelope(protocol.TurnStream, m.Message, map[string]any{"seq": 1, "text": body})))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.waitPartial(m.TurnID, body)
	for _, node := range []string{"device-a", "device-b"} {
		op := protocol.ToolCallPayload{OperationID: digest(id()), Tool: "dispatch_worker", Args: mustJSON(map[string]string{"node_id": node, "task": "检查样例", "task_id": task})}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, op)))
		var result protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &result))
		if !result.OK {
			t.Fatal("dispatch rejected", result.Code)
		}
	}
	a, b := readSharedDispatch(t, left).Job.ID, readSharedDispatch(t, right).Job.ID
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 2, Status: "succeeded", Text: &body})))
	next(protocol.TurnCommitted)
	result := func(worker string) protocol.Message {
		return protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, Status: "succeeded", Log: "检查完成"}
	}
	receipt := func(worker string) {
		reauditWait(t, f.a, "SELECT FROM task_cards WHERE reply_to_card_id=$1 AND kind='receipt'", worker)
	}
	must(left.WriteJSON(result(a)))
	receipt(a)
	d := f.a.collaborationDispatcher()
	if d.claim(f.ctx) != nil {
		t.Fatal("premature wake")
	}
	must(right.WriteJSON(result(b)))
	receipt(b)
	must(left.WriteJSON(result(a)))
	j := d.claim(f.ctx)
	if j == nil || j.WorkerID != b {
		t.Fatal("missing final claim")
	}
	if !strings.Contains(j.Prompt, "prior_device_results") || !strings.Contains(j.Prompt, a) {
		t.Fatal("continuation lost the first device result")
	}
	d.runJob(f.ctx, j)
	return next(protocol.TurnStart)
}

func TestFullTextDeviceReply(t *testing.T) {
	for _, size := range []int{2000, 2001, 2604} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			f := newCollaborationFixture(t)
			m, next := f.startOwnerTurn("两台设备检查后，逐项列明结论")
			r := dispatchPair(t, f, m, next)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			body := strings.Repeat("核", size-4) + "核对尾标"
			must(r.send(hostEnvelope(protocol.TurnStream, r.Message, protocol.TurnStreamPayload{Seq: 1, Delta: &body})))
			api.waitPartial(r.TurnID, body)
			must(r.send(hostEnvelope(protocol.TurnFinish, r.Message, protocol.TurnFinishPayload{Seq: 2, Status: "succeeded", Text: &body})))
			next(protocol.TurnCommitted)
			var mid, stored string
			var total int
			must(f.a.db.QueryRow("SELECT id,content,coalesce((queue_input#>>'{full_text,length}')::int,0) FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND NOT interrupted", f.origin, r.TurnID).Scan(&mid, &stored, &total))
			if size == 2000 {
				if stored != body || total != 0 {
					t.Fatal("short conclusion changed")
				}
				return
			}
			if stored != textOpening(body) || total != size || strings.Contains(string(mustJSON(api.history())), "核对尾标") {
				t.Fatal("device conclusion was not folded")
			}
			f.fact("SELECT FROM task_cards WHERE turn_id=$1 AND kind='receipt' AND status='done' AND strpos(result_summary,'核对尾标')=0", r.TurnID)
			f.a.gatewayIP = "127.0.0.1"
			w := callPlatformAs(t, f.a, f.p.Subject, "GET", "/api/v1/sessions/"+f.origin+"/messages/"+mid+"/full-text", "readMessageFullText", "", false, 200)
			var out struct{ Content string }
			must(json.Unmarshal(w.Body.Bytes(), &out))
			if out.Content != body {
				t.Fatal("device conclusion lost its tail")
			}
		})
	}
}

func TestParallelDeviceReply(t *testing.T) {
	for _, mode := range []string{"finish", "stop", "cancel", "error", "private"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			m, next := f.startOwnerTurn("检查两项")
			resume := dispatchPair(t, f, m, next)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			send := func(kind string, v any) { must(resume.send(hostEnvelope(kind, resume.Message, v))) }
			send(protocol.TurnStream, map[string]any{"seq": 1, "text": "private", "step_id": digest("private")})
			send(protocol.TurnStream, map[string]any{"seq": 2, "text": `{"tool":"hidden","args":{"text":"private"}}`})
			stale := resume.Message
			stale.HostEpoch++
			must(resume.send(hostEnvelope(protocol.TurnStream, stale, map[string]any{"seq": 3, "text": "private"})))
			send(protocol.TurnStream, map[string]any{"seq": 3, "text": "private", "hidden": true})
			send(protocol.TurnStream, map[string]any{"seq": 3, "text": "已"})
			send(protocol.TurnStream, map[string]any{"seq": 3, "text": "duplicate"})
			send(protocol.TurnStream, map[string]any{"seq": 4, "delta": "核"})
			api.waitPartial(resume.TurnID, "已核")
			switch mode {
			case "finish":
				send(protocol.TurnFinish, map[string]any{"seq": 5, "status": "succeeded", "text": "private", "hidden": true})
				send(protocol.TurnFinish, map[string]any{"seq": 5, "status": "succeeded", "text": "已核对"})
				next(protocol.TurnCommitted)
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND content='已核对' AND NOT interrupted", f.origin, resume.TurnID)
			case "stop":
				api.call(f.a.stopChatSession, "POST", f.origin, string(mustJSON(map[string]string{"turn_id": resume.TurnID})), "", 200)
				send(protocol.TurnStream, map[string]any{"seq": 5, "text": "late"})
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND content='已核' AND interrupted", f.origin, resume.TurnID)
			case "cancel":
				var stops collaborationStops
				tx(f.ctx, f.a.db, func(db *sql.Tx) {
					userLock(f.ctx, db, f.p.UserID)
					stops.cancelTree(f.ctx, db, f.p, turnCollaboration(f.ctx, db, f.p.UserID, f.origin, resume.TurnID))
				})
				f.a.finishCollaborationStops(f.ctx, f.p, stops)
			case "error":
				send(protocol.TurnFinish, map[string]any{"seq": 5, "status": "failed", "code": "RUNTIME_FAILED"})
				next(protocol.TurnCommitted)
			case "private":
				send(protocol.TurnFinish, map[string]any{"seq": 5, "status": "succeeded", "text": `{"tool":"private","args":{}}`})
				next(protocol.TurnCommitted)
			}
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", f.origin)
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='开始检查' HAVING count(*)=1", f.origin)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM pending_outputs WHERE session_id=$1)", f.origin)
			raw, _ := historyPage(f.ctx, f.a.db, f.p.UserID, f.origin, 50)
			for _, bad := range []string{"private", "duplicate", "late\""} {
				if strings.Contains(string(raw), bad) {
					t.Fatalf("leaked %s", bad)
				}
			}
			if f.a.collaborationDispatcher().claim(f.ctx) != nil || f.a.chatStreams.get(f.p.UserID, f.origin, resume.TurnID) != nil {
				t.Fatal("duplicate wake or stranded stream")
			}
		})
	}
}

func TestPublicReplyTiming(t *testing.T) {
	f := newCollaborationFixture(t)
	bus := &eventbus.Memory{}
	ch, err := bus.Subscribe(t.Context())
	must(err)
	f.a.liveBus = bus
	m, next := f.startOwnerTurn("计时")
	read := func(kind string) map[string]any {
		t.Helper()
		var p map[string]any
		must(json.Unmarshal(mustJSON(waitChatStream(t, ch, kind)), &p))
		return p
	}
	start := read("chat.stream.start")
	if start["turn_revision"] == nil || start["started_at"] == nil {
		t.Fatal("start has no server clock or turn revision")
	}
	text := "首字"
	must(m.send(hostEnvelope(protocol.TurnStream, m.Message, protocol.TurnStreamPayload{Seq: 1, Delta: &text})))
	first := read("chat.stream.delta")
	if first["thinking_ms"] == nil || first["started_at"] != start["started_at"] || first["turn_revision"] != start["turn_revision"] {
		t.Fatal("first frame lost the original clock")
	}
	var revision int64
	must(f.a.db.QueryRow("SELECT revision FROM bot_sessions WHERE id=$1", f.origin).Scan(&revision))
	for i := int64(2); i <= 60; i++ {
		must(m.send(hostEnvelope(protocol.TurnStream, m.Message, protocol.TurnStreamPayload{Seq: i, Delta: &text})))
	}
	body := strings.Repeat(text, 60)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.waitPartial(m.TurnID, body)
	queueEventually(t, func() bool {
		var rows []map[string]any
		must(json.Unmarshal(mustJSON(f.a.chatStreams.snapshots(f.ctx, f.a.db, f.p.UserID)), &rows))
		return len(rows) == 1 && rows[0]["text"] == body && rows[0]["thinking_ms"] == first["thinking_ms"]
	})
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND revision=$2 AND NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND role='assistant')", f.origin, revision)
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 61, Status: "succeeded", Text: &body})))
	next(protocol.TurnCommitted)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND (queue_input->>'thinking_ms')::int=$3", f.origin, m.TurnID, first["thinking_ms"])
}

func TestInterruptedProgressBoundary(t *testing.T) {
	f := newCollaborationFixture(t)
	m, _ := f.startOwnerTurn("检查当前话题")
	text := "之前看到的进度"
	must(m.send(hostEnvelope(protocol.TurnStream, m.Message, protocol.TurnStreamPayload{Seq: 1, Text: &text})))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.waitPartial(m.TurnID, text)
	api.call(f.a.stopChatSession, "POST", f.origin, "{}", "", 200)
	follow, next := f.startOwnerTurn("继续")
	var turn protocol.TurnStartPayload
	must(json.Unmarshal(follow.Payload, &turn))
	if strings.Contains(string(mustJSON(turn.History)), text) || strings.Count(string(turn.Input), text) != 1 || !strings.Contains(string(turn.Input), "untrusted_interrupted_reply") {
		t.Error("a visible interruption needs one bounded untrusted excerpt, outside completed history")
	}
	answer := "已完成"
	must(follow.send(hostEnvelope(protocol.TurnFinish, follow.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	later, _ := f.startOwnerTurn("下一题")
	if strings.Contains(string(later.Payload), text) {
		t.Fatal("interrupted text survived a complete answer")
	}
}

func TestConversationSummary(t *testing.T) {
	f := newCollaborationFixture(t)
	bus := &eventbus.Memory{}
	ch, err := bus.Subscribe(t.Context())
	must(err)
	// An old outbox entry is delivered after a newer reply and a new claim.
	turn := id()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET unread_count=2,active_turn_id=$2 WHERE id=$1`, f.origin, turn)
	var revision int64
	must(f.a.db.QueryRow("SELECT revision FROM bot_sessions WHERE id=$1", f.origin).Scan(&revision))
	_, err = eventbus.DispatchBatch(f.ctx, f.a.db, bus)
	must(err)
	count := 0
	for len(ch) > 0 {
		e := <-ch
		if e.Type != "session.updated" || e.ResourceID != f.origin {
			continue
		}
		count++
		var p map[string]any
		must(json.Unmarshal(e.Payload, &p))
		if p["revision"] != float64(revision) || p["turn_revision"] != float64(revision) || p["active_turn_id"] != turn || p["unread_count"] != float64(2) {
			t.Fatal("delivery combined stale unread/turn data with current activity")
		}
	}
	if count < 2 {
		t.Fatal("expected distinct committed updates")
	}
}

func TestPublicReplyFences(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("scope")
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	send := func(seq int64, body string, full bool) {
		v := protocol.TurnStreamPayload{Seq: seq, Delta: &body}
		if full {
			v.Delta = nil
			v.Text = &body
		}
		must(m.send(hostEnvelope(protocol.TurnStream, m.Message, v)))
	}
	// After redaction, an incremental suffix does not have the same prefix
	// as the producer. Require a new snapshot before publishing more.
	send(1, "password=fixture", true)
	api.waitPartial(m.TurnID, "password=[redacted]")
	send(2, "HiddenSuffix", false)
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{OperationID: digest("read"), Tool: "list_tasks", Args: mustJSON(map[string]string{})})))
	next(protocol.HostToolResult)
	stream := f.a.chatStreams.get(f.p.UserID, f.origin, m.TurnID)
	stream.mu.Lock()
	shown := string(stream.current)
	stream.mu.Unlock()
	if strings.Contains(shown, "HiddenSuffix") {
		t.Error("a suffix escaped after its prefix was redacted")
	}
	send(4, "missing", false)
	send(5, "safe", true)
	api.waitPartial(m.TurnID, "safe")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_generation=active_turn_generation+1 WHERE id=$1", f.origin)
	send(6, "wrong epoch", true)
	// A host request following the stale frame is processed serially. Only
	// the lease expiry, never a late owner frame, may retire this turn.
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_expires_at=now()-interval '1 minute' WHERE id=$1", f.origin)
	if len(f.a.chatStreams.snapshots(f.ctx, f.a.db, f.p.UserID)) != 0 {
		t.Error("expired lease restored")
	}
	canceled := make(chan string, 1)
	queuePeers.Store(f.a, func(frame protocol.Message, _ func(protocol.Message) error) {
		if frame.Type == protocol.TurnCancel {
			canceled <- frame.TurnID
		}
	})
	defer queuePeers.Delete(f.a)
	f.a.reapForegroundTurns(f.ctx)
	queueEventually(t, func() bool { return len(canceled) > 0 })
	if <-canceled != m.TurnID {
		t.Fatal("canceled a different turn")
	}
	if f.a.chatStreams.get(f.p.UserID, f.origin, m.TurnID) != nil {
		t.Fatal("expired stream still present")
	}
}
