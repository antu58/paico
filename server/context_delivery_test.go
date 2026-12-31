package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Keep the real WebSocket writer occupied until the competing operation
// has arrived. No delivery flags, time delays or synthetic turn grants.
func waitContextQueue(t *testing.T, caller string) {
	t.Helper()
	buf := make([]byte, 1<<20)
	queueEventually(t, func() bool {
		for _, stack := range bytes.Split(buf[:runtime.Stack(buf, true)], []byte("\n\n")) {
			// A woken goroutine can still have the previous lock in its stack.
			if bytes.Contains(stack, []byte("[sync.Mutex.Lock]")) && bytes.Contains(stack, []byte(caller)) {
				return true
			}
		}
		return false
	})
}

func (f topicTest) queuedPeer() func(string) hostPacket {
	next := f.contextPeer(protocol.MaxContextBytes)
	ch, _ := hostObservers.Load(f.a)
	queuePeers.Store(f.a, func(m protocol.Message, send func(protocol.Message) error) {
		if m.Type == protocol.TurnCancel {
			ch.(chan hostPacket) <- hostPacket{m, send}
		}
	})
	f.t.Cleanup(func() { queuePeers.Delete(f.a) })
	return next
}

func (f topicTest) markContext(id string) {
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		userLock(f.ctx, t, f.p.UserID)
		exec(f.ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, id)
	})
}

// Pause on the first outgoing context frame while the real socket writer
// still owns the connection. No ordering assumptions about mutex waiters.
type fixtureUpgrade struct{ http.ResponseWriter }

func (w fixtureUpgrade) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	return &fixtureWire{Conn: conn}, rw, err
}

type fixtureWire struct {
	net.Conn
	beforeContext atomic.Pointer[func()]
}

func (w *fixtureWire) Write(data []byte) (int, error) {
	if hook := w.beforeContext.Load(); hook != nil && bytes.Contains(data, []byte(protocol.TurnContext)) && w.beforeContext.CompareAndSwap(hook, nil) {
		(*hook)()
	}
	return w.Conn.Write(data)
}

func TestContextQueuedDelivery(t *testing.T) {
	for _, name := range []string{"control", "earlyFinish", "earlyTool", "earlyText", "earlyRefusal", "cancel", "sourceChange", "edited", "deleted",
		"hostControl", "hostMark", "hostEdit", "hostDelete", "hostStop", "bothLocks",
		"pairSingle", "pairFinish", "pairTool", "pairDraft", "pairRefusal", "burst"} {
		t.Run(name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("long", 200000)
			exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
 SELECT md5($1||n::text),$1,'user',repeat('字',1600),'{"owner_workbench":true}' FROM generate_series(1,44) n`, f.origin)
			const marker = "only in the queued body"
			mid := f.contextMessage(f.origin, marker)
			// Leave the last question unanswered to exercise multi-frame delivery.
			exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), mid)
			next := f.queuedPeer()
			n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
			// Keep the next turn authorization blocked until we own the
			// socket. The first frame has already passed its authorization.
			hold := n.host.mu.Lock
			wire := n.ws.UnderlyingConn().(*fixtureWire)
			wire.beforeContext.Store(&hold)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			api.send("question", "queue", nil, 202)
			m := next(protocol.TurnStart)
			send := func(kind string, v any) { must(m.send(hostEnvelope(kind, m.Message, v))) }
			read := func(arg string, value string) {
				send(protocol.HostToolCall, protocol.ToolCallPayload{Tool: "read_context", OperationID: digest(arg), Args: mustJSON(map[string]string{arg: value})})
			}
			prefix := next(protocol.TurnContext)
			if wire.beforeContext.Load() != nil {
				t.Fatal("missing socket write")
			}
			var first, last protocol.TurnContextPayload
			func() {
				must(json.Unmarshal(prefix.Payload, &first))
				if first.Offset != 0 || len(first.Text) >= first.Total || strings.Contains(first.Text, marker) {
					t.Fatal("expected only the prefix on the wire")
				}
				if !strings.HasPrefix(name, "host") {
					n.mu.Lock()
					n.host.mu.Unlock()
					waitContextQueue(t, "(*nodeConn).send(")
					if name == "bothLocks" {
						n.host.mu.Lock()
						n.mu.Unlock()
					} else {
						defer n.mu.Unlock()
					}
				}
				if strings.HasPrefix(name, "host") || name == "bothLocks" {
					defer n.host.mu.Unlock()
					waitContextQueue(t, "(*hostTurn).sendPiece")
					if !n.mu.TryLock() {
						t.Fatal("validation held connection writer")
					}
					n.mu.Unlock()
				}
				text := "premature"
				switch name {
				case "pairSingle", "pairFinish", "pairTool", "pairDraft", "pairRefusal", "burst":
					send(protocol.TurnStream, protocol.TurnStreamPayload{Seq: 1, Text: &text})
					waitContextQueue(t, "(*app).hostTurnFrame")
					// The first response is still in the ordered reader. All
					// subsequent frames precede the final outbound write.
					switch name {
					case "pairFinish":
						send(protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 2, Status: "succeeded", Text: &text})
					case "pairTool":
						read("message_id", mid)
					case "pairDraft":
						send(protocol.TurnStream, protocol.TurnStreamPayload{Seq: 2, Text: &text})
					case "pairRefusal":
						send(protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 2, Status: "failed", Code: "MODEL_TIMEOUT"})
					case "burst":
						for i := range 48 {
							send(protocol.TurnStream, protocol.TurnStreamPayload{Seq: int64(i + 2), Text: &text})
						}
						read("message_id", mid)
						send(protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 50, Status: "succeeded", Text: &text})
					}
				case "earlyFinish":
					send(protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})
				case "earlyTool":
					read("message_id", mid)
				case "earlyText":
					send(protocol.TurnStream, protocol.TurnStreamPayload{Seq: 1, Text: &text})
				case "earlyRefusal":
					send(protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "MODEL_TIMEOUT"})
				case "cancel", "hostStop":
					var stopped stoppedChatTurn
					tx(f.ctx, f.a.db, func(db *sql.Tx) {
						userLock(f.ctx, db, f.p.UserID)
						stopped = f.a.stopChatTurnTx(f.ctx, db, f.p, f.origin, nil, m.TurnID)
					})
					f.a.finishStoppedChat(f.p, f.origin, stopped)
					go f.a.cancelHost(f.p, m.TurnID)
					waitContextQueue(t, "(*app).cancelHost")
				case "sourceChange", "hostMark", "bothLocks":
					f.markContext(mid)
				case "edited", "hostEdit":
					exec(f.ctx, f.a.db, "UPDATE session_messages SET content='revised' WHERE id=$1", mid)
				case "deleted", "hostDelete":
					exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", mid)
				}
				if strings.HasPrefix(name, "early") {
					waitContextQueue(t, "(*app).hostTurnFrame")
				}
			}()
			switch name {
			case "cancel", "sourceChange", "edited", "deleted", "earlyRefusal", "hostMark", "hostStop", "hostDelete", "hostEdit", "bothLocks", "pairRefusal":
				next(protocol.TurnCancel)
				queueEventually(t, func() bool {
					return !exists(f.ctx, f.a.db, "SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", f.origin, m.TurnID)
				})
				return
			}
			must(json.Unmarshal(next(protocol.TurnContext).Payload, &last))
			if last.Offset != len(first.Text) || last.Total != first.Total || last.Offset+len(last.Text) != last.Total || !strings.Contains(last.Text, marker) {
				t.Fatal("missing or incomplete final piece")
			}
			if name == "control" {
				// Even after delivery a response without this exact receipt is stale.
				stale := hostEnvelope(protocol.TurnStream, m.Message, protocol.TurnStreamPayload{Seq: 1, Text: new("wrong receipt")})
				stale.ContextReceipt = id()
				must(m.send(stale))
			}
			// A later legitimate query must be the first result, after the early
			// frame has passed through the same ordered socket read loop.
			if name != "pairFinish" {
				read("query", "question")
				result := next(protocol.HostToolResult)
				if !bytes.Contains(result.Payload, []byte(`"matches"`)) {
					t.Fatalf("premature read returned %s", result.Payload)
				}
			}
			stream := f.a.chatStreams.get(f.p.UserID, f.origin, m.TurnID)
			if stream == nil {
				t.Fatal("premature finish ended the stream")
			}
			stream.mu.Lock()
			draft := string(stream.current)
			stream.mu.Unlock()
			if draft != "" {
				t.Fatal("premature draft", draft)
			}
			answer := "real answer"
			send(protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 51, Status: "succeeded", Text: &answer})
			next(protocol.TurnCommitted)
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND status='sent' AND content=$3 HAVING count(*)=1", f.origin, m.TurnID, answer)
		})
	}
}

func (f topicTest) contextProbe(mid string) (callContext, *contextPreparation) {
	_, finish := f.contextTurn("核对")
	f.a.callsMu.Lock()
	c := f.a.calls[f.sender]
	f.a.callsMu.Unlock()
	finish()
	x := c.host
	p := &contextPreparation{point: contextPoint{through: mid, count: 1}, engine: x.offer.TurnEngine, user: c.Actor.UserID, bot: c.Bot, connection: x.frame.ConnectionID, epoch: x.frame.HostEpoch, budget: 16 << 10, capacity: protocol.MaxContextBytes}
	must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE id=$1", mid).Scan(&p.point.position))
	return c, p
}

func TestContextQueuedSelection(t *testing.T) {
	for _, name := range []string{"control", "earlySuccess", "pairSingle", "pair", "earlyRefusal", "pairRefusal", "wrongReceipt",
		"routeWhileQueued", "markWhileQueued", "cancelWhileQueued", "hostControl", "hostMark"} {
		t.Run(name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			mid := f.contextMessage(f.origin, "名单不要公开。")
			c, p := f.contextProbe(mid)
			next := f.queuedPeer()
			ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
			done := make(chan struct{})
			go func() { defer close(done); f.a.selectContext(ctx, c, p) }()
			defer func() { cancel(); <-done }()
			m := next(protocol.TurnStart)
			choice := `{"pick":[["constraints",1]],"replace":[]}`
			reply := hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &choice})
			func() {
				lock := &c.host.n.mu
				if strings.HasPrefix(name, "host") {
					lock = &c.host.n.host.mu
				}
				lock.Lock()
				defer lock.Unlock()
				waitContextQueue(t, "(*nodeConn).send(")
				switch name {
				case "earlySuccess", "pairSingle", "pair", "pairRefusal":
					must(m.send(reply))
					waitContextQueue(t, "(*app).hostFrame")
					if name == "pair" {
						must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 2, Text: &choice})))
					} else if name == "pairRefusal" {
						must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "failed", Seq: 2, Code: "MODEL_TIMEOUT"})))
					}
				case "earlyRefusal":
					must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "MODEL_TIMEOUT"})))
					select {
					case <-done:
					case <-time.After(2 * time.Second):
						t.Fatal("background refusal blocked on pending write")
					}
				case "routeWhileQueued":
					f.contextModel("another", 32000)
				case "markWhileQueued", "hostMark":
					f.markContext(mid)
				case "cancelWhileQueued":
					cancel()
					<-done
				}
			}()
			success := name == "control" || name == "hostControl"
			if success || name == "earlySuccess" || name == "pair" || name == "pairSingle" || name == "wrongReceipt" {
				next(protocol.TurnContext)
				if name == "wrongReceipt" {
					reply.ContextReceipt = id()
					must(m.send(reply))
				}
				if !success {
					reply = hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "failed", Seq: 3})
				}
				must(m.send(reply))
			}
			next(protocol.TurnCancel)
			<-done
			if p.ready.Load() != success {
				t.Fatal("invalid background result admitted", p.ready.Load())
			}
		})
	}
}
