package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// A buffered response can be read long after it was sent. Only the last
// fragment carries the unique value which the kernel must echo.
type hostDelivery struct {
	sync.Mutex
	receipt string
	abort   error
	waiting atomic.Bool
}

// An explicit refusal may abort a pending send, but never supplies
// output, usage or a retry instruction until the body has been received.
func (d *hostDelivery) accepts(n *nodeConn, m protocol.Message, pending *bool, cancel context.CancelFunc) bool {
	var v protocol.TurnFinishPayload
	refused := m.Type == protocol.TurnFinish && m.ContextReceipt == "" && json.Unmarshal(m.Payload, &v) == nil && v.Seq > 0 && (v.Status == "failed" || v.Status == "canceled")
	locked := d.TryLock()
	if refused && cancel != nil && (!locked || *pending) {
		cancel()
	}
	if !locked {
		d.waiting.Store(true)
		d.Lock()
	}
	defer d.Unlock()
	if *pending && refused {
		v.SanitizeFailure()
		d.abort = turnFailure{modelFailure(strings.ToLower(v.Code)), n.TrustedCloud}
	}
	return !*pending && m.ContextReceipt == d.receipt
}

// A blocked reader may have a refusal behind the first early response.
// Let it process all frames preceding a fresh pong before revalidation.
// Neither the socket writer nor the turn table is held during this wait.
func (n *nodeConn) drainReplies() bool {
	key, done := id(), make(chan struct{})
	n.host.pings.Store(key, done)
	defer n.host.pings.Delete(key)
	until := time.Now().Add(5 * time.Second)
	if n.ws.WriteControl(websocket.PingMessage, []byte(key), until) != nil {
		return false
	}
	select {
	case <-done:
		return true
	case <-n.host.done:
	case <-time.After(time.Until(until)):
	}
	return false
}

func (d *hostDelivery) send(n *nodeConn, m protocol.Message, pending *bool, last bool, valid ...func() bool) bool {
	// Let queued cancellations and other turns run after both locks are
	// released, even on a single scheduler thread.
	if !last && m.Type == protocol.TurnContext {
		defer runtime.Gosched()
	}
	d.Lock()
	defer d.Unlock()
	if !*pending {
		return false
	}
	if last && m.Type == protocol.TurnContext {
		m.ContextReceipt = id()
	}
	l := n.host
	live := func() bool {
		// Retry the entire proof after *either* lock queues. No database
		// read is made under a connection, account or turn-table lock.
		for d.abort == nil && (len(valid) == 0 || valid[0]()) {
			if d.waiting.Swap(false) {
				d.Unlock()
				ok := n.drainReplies()
				d.Lock()
				if !ok {
					return false
				}
				continue
			}
			if !l.mu.TryLock() {
				l.mu.Lock()
				l.mu.Unlock()
				continue
			}
			x, w := l.turns[m.TurnID], l.pending[m.RequestID]
			l.mu.Unlock()
			return x != nil && &x.delivery == d || w != nil && &w.delivery == d
		}
		return false
	}
	if !n.sendHost(m, live) {
		return false
	}
	d.receipt = m.ContextReceipt
	*pending = !last
	return true
}

type hostWait struct {
	frame    protocol.Message
	reply    string
	ch       chan protocol.Message
	delivery hostDelivery
	pending  bool
	cancel   context.CancelFunc
}
type hostLink struct {
	actor         actor
	node          string
	done          chan struct{}
	state         atomic.Pointer[protocol.HostStatePayload]
	syncMu, mu    sync.Mutex
	syncID        string
	assigned      map[string]int64
	pending       map[string]*hostWait
	turns         map[string]*hostTurn
	memoryCommits sync.Map
	upkeep        sync.Map // bot -> last issued upkeep request
	pings         sync.Map
}

func hostEnvelope(kind string, m protocol.Message, body any) protocol.Message {
	return protocol.Message{Type: kind, RequestID: m.RequestID, ContextReceipt: m.ContextReceipt, ConnectionID: m.ConnectionID, BotID: m.BotID, HostEpoch: m.HostEpoch, SessionID: m.SessionID, TurnID: m.TurnID, Payload: mustJSON(body)}
}
func matchesHost(x, y protocol.Message) bool {
	return x.ConnectionID == y.ConnectionID && x.RequestID == y.RequestID && x.BotID == y.BotID && x.HostEpoch == y.HostEpoch && x.SessionID == y.SessionID && x.TurnID == y.TurnID
}
func (n *nodeConn) sendHost(m protocol.Message, valid ...func() bool) bool {
	frame := append(mustJSON(m), '\n')
	return len(frame) <= protocol.MaxHostFrameBytes && n.send(frame, valid...) == nil
}
func (n *nodeConn) askHost(ctx context.Context, m protocol.Message, reply string, d time.Duration, out any) string {
	return n.askHostBody(ctx, m, reply, d, out, nil, nil)
}

func (n *nodeConn) askHostBody(ctx context.Context, m protocol.Message, reply string, d time.Duration, out any, body []byte, valid func() bool) string {
	l := n.host
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	w := &hostWait{frame: m, reply: reply, ch: make(chan protocol.Message, 1), pending: len(body) > 0}
	if w.pending {
		w.cancel = cancel
	}
	l.mu.Lock()
	if len(l.pending) >= 64 {
		l.mu.Unlock()
		return "HOST_TIMEOUT"
	}
	l.pending[m.RequestID] = w
	l.mu.Unlock()
	defer func() { l.mu.Lock(); delete(l.pending, m.RequestID); l.mu.Unlock() }()
	failed := make(chan struct{})
	go func() {
		if !n.sendHost(m) {
			close(failed)
		} else if m.Type == protocol.TurnStart {
			// A one-shot turn never commits. Order cancellation after the start
			// even when the client disconnects during the socket write.
			live := func() bool { return ctx.Err() == nil && valid() && ctx.Err() == nil }
			for part := range protocol.ContextParts(body) {
				last := part.Offset+len(part.Text) == part.Total
				frame := hostEnvelope(protocol.TurnContext, m, part)
				if !w.delivery.send(n, frame, &w.pending, last, live) {
					close(failed)
					break
				}
			}
			<-ctx.Done()
			_ = n.sendControl(hostEnvelope(protocol.TurnCancel, m, protocol.TurnCancelPayload{Reason: "request ended"}))
		}
	}()
	select {
	case <-ctx.Done():
		return "HOST_TIMEOUT"
	case <-failed:
	case <-l.done:
	case got := <-w.ch:
		if json.Unmarshal(got.Payload, out) == nil {
			return ""
		}
	}
	if n.paused.Load() {
		return devicePausedCode
	}
	return "PAI_HOST_OFFLINE"
}
func (a *app) userHosts(p actor) []*nodeConn {
	a.nodesMu.Lock()
	var list []*nodeConn
	for _, n := range a.nodes {
		if n.host != nil && n.host.actor.UserID == p.UserID {
			list = append(list, n)
		}
	}
	a.nodesMu.Unlock()
	return list
}

// Revoke local process reuse even when there is no active turn to cancel.
func (a *app) invalidateHost(p actor, node, bot, session string) {
	for _, n := range a.userHosts(p) {
		if node != "" && n.host.node != node {
			continue
		}
		if bot != "" {
			n.host.mu.Lock()
			_, assigned := n.host.assigned[bot]
			n.host.mu.Unlock()
			if !assigned {
				continue
			}
		}
		if bot != "" && session != "" {
			n.host.upkeep.Delete(bot)
			n.host.memoryCommits.Range(func(key, _ any) bool {
				r := key.(memoryReceipt)
				if r.bot == bot && r.session == session {
					n.host.memoryCommits.Delete(key)
				}
				return true
			})
		}
		if n.sendControl(protocol.Message{Type: protocol.HostInvalidate, RequestID: id(), ConnectionID: n.generation, BotID: bot, SessionID: session}) != nil {
			n.ws.Close()
		}
	}
}
func (a *app) syncHosts(p actor) {
	for _, n := range a.userHosts(p) {
		a.syncHost(context.Background(), n)
	}
}
func (a *app) syncHost(ctx context.Context, n *nodeConn) {
	l := n.host
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	p := l.actor
	if n.paused.Load() {
		// Complete the initial handshake without sending assignments, preferences or cleanup.
		l.mu.Lock()
		initial := l.syncID == ""
		if initial {
			l.syncID = id()
		}
		req := l.syncID
		l.mu.Unlock()
		if initial {
			_ = n.sendControl(protocol.Message{Type: protocol.HostSync, ConnectionID: n.generation, RequestID: req, Payload: mustJSON(protocol.HostSyncPayload{Bots: []protocol.HostAssignment{}})})
		}
		return
	}
	upkeep := memoryUpkeepConfig()
	s := protocol.HostSyncPayload{Timezone: userZone(ctx, a.db, p.UserID).String(), NightlyHour: upkeep.hour}
	must(a.db.QueryRowContext(ctx, `SELECT memory_upkeep_enabled FROM users WHERE id=$1 AND subject=$2 AND deleted_at IS NULL`, p.UserID, p.Subject).Scan(&s.UpkeepEnabled))
	s.UpkeepEnabled = s.UpkeepEnabled && upkeep.enabled
	must(json.Unmarshal(many(ctx, a.db, `SELECT id,host_epoch,profile_seq,CASE WHEN setup_status='ready' THEN coalesce(nullif(persona,''),concat_ws(E'\n','# '||name,summary)) END AS soul,CASE WHEN setup_status='initializing' THEN setup_attempt END AS setup_attempt FROM bots WHERE user_id=$1 AND host_node_id=$2 AND deleted_at IS NULL AND deleting_at IS NULL ORDER BY id`, p.UserID, l.node), &s.Bots))
	rows, err := a.db.QueryContext(ctx, "SELECT bot_id FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND strpos(bot_id,':')=0 ORDER BY bot_id", p.UserID, l.node)
	must(err)
	defer rows.Close()
	for rows.Next() {
		var bot string
		must(rows.Scan(&bot))
		s.Cleanup = append(s.Cleanup, bot)
	}
	must(rows.Err())
	req := id()
	l.mu.Lock()
	l.syncID = req
	l.assigned = map[string]int64{}
	for _, b := range s.Bots {
		l.assigned[b.ID] = b.HostEpoch
	}
	l.mu.Unlock()
	frame := protocol.Message{Type: protocol.HostSync, ConnectionID: n.generation, RequestID: req, Payload: mustJSON(s)}
	if len(mustJSON(frame)) > protocol.MaxHostFrameBytes {
		n.ws.Close()
	} else if err := n.send(frame); err != nil && err != errDevicePaused {
		n.ws.Close()
	}
}
func (a *app) hostFrame(ctx context.Context, n *nodeConn, m protocol.Message) bool {
	switch m.Type {
	case protocol.HostState, protocol.ModelResolved, protocol.PaiSetupResult, protocol.PaiPrepared, protocol.TurnReady, protocol.MemoryChanged, protocol.UpkeepContext, protocol.TurnStream, protocol.TurnFinish, protocol.HostToolCall:
	default:
		return false
	}
	l := n.host
	p := l.actor
	if !m.FitsHostFrame() || !validID.MatchString(m.RequestID) || m.ConnectionID != n.generation || m.UserID != "" && m.UserID != p.UserID || len(m.Payload) == 0 {
		return true
	}
	switch m.Type {
	case protocol.HostState:
		var s protocol.HostStatePayload
		if m.BotID != "" || m.HostEpoch != 0 || json.Unmarshal(m.Payload, &s) != nil || s.Bots == nil {
			return true
		}
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			l.mu.Lock()
			current := l.syncID == m.RequestID && len(s.Bots) == len(l.assigned)
			seen := map[string]bool{}
			for _, b := range s.Bots {
				if seen[b.ID] || b.HostEpoch <= 0 || l.assigned[b.ID] != b.HostEpoch || (b.State != "initializing" && b.State != "ready" && b.State != "storage_unavailable") {
					current = false
					break
				}
				seen[b.ID] = true
			}
			l.mu.Unlock()
			if !current || !exists(ctx, t, `SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online`, p.UserID, l.node, n.generation) {
				return
			}
			if len(s.Cleaned) > 0 {
				exec(ctx, t, "DELETE FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND strpos(bot_id,':')=0 AND bot_id IN (SELECT jsonb_array_elements_text($3::jsonb))", p.UserID, l.node, string(mustJSON(s.Cleaned)))
				s.Cleaned = nil
			}
			if reflect.DeepEqual(l.state.Load(), &s) {
				return
			}
			// Recover the watermark after migration or a lost memory.changed frame.
			for _, b := range s.Bots {
				if b.State == "ready" && b.MemoryUpdatedAt != nil {
					exec(ctx, t, `UPDATE bots SET memory_updated_at=least($5,clock_timestamp())
 WHERE user_id=$1 AND host_node_id=$2 AND id=$3 AND host_epoch=$4 AND deleted_at IS NULL AND deleting_at IS NULL
 AND (memory_updated_at IS NULL OR memory_updated_at<$5)`, p.UserID, l.node, b.ID, b.HostEpoch, *b.MemoryUpdatedAt)
				}
			}
			old := l.state.Swap(&s)
			onTransactionRollback(t, func() { l.state.Store(old) })
			a.markHostReady(ctx, t, p, l.node)
			exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('node.updated',$1,'node',$2,'{}')`, p.UserID, l.node)
		})
	case protocol.ModelResolved, protocol.PaiSetupResult, protocol.PaiPrepared, protocol.TurnReady, protocol.TurnFinish:
		l.mu.Lock()
		w := l.pending[m.RequestID]
		l.mu.Unlock()
		if w == nil && m.Type == protocol.TurnFinish {
			a.hostTurnFrame(ctx, n, m)
		} else if w != nil && w.reply == m.Type && matchesHost(w.frame, m) && w.delivery.accepts(n, m, &w.pending, w.cancel) {
			select {
			case w.ch <- m:
			default:
			}
		}
	case protocol.MemoryChanged:
		// The bot.updated event already carries the timestamp invalidation.
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			if !a.hostOwns(ctx, t, n, m) {
				return
			}
			if m.SessionID == "" {
				if m.TurnID != "" || !l.upkeep.CompareAndDelete(m.BotID, m.RequestID) {
					return
				}
			} else if !l.recordMemoryUpdate(ctx, t, p.UserID, m) {
				return
			}
			exec(ctx, t, "UPDATE bots SET memory_updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2", p.UserID, m.BotID)
		})
	case protocol.UpkeepContext:
		if !n.paused.Load() && a.hostOwns(ctx, a.db, n, m) {
			// An original may be on this same socket; leave the reader free for its receipt.
			n.host.upkeep.Store(m.BotID, &m)
			go a.hostUpkeep(ctx, n, &m)
		}
	default:
		a.hostTurnFrame(ctx, n, m)
	}
	return true
}

type memoryReceipt struct {
	bot, session, turn, message string
	epoch                       int64
}

// A silent card can relinquish its turn as soon as it delegates. Bind the
// one-shot notification to Core's actual commit, not a guessed message pair.
func (n *nodeConn) commitTurn(m protocol.Message, result protocol.TurnCommittedPayload) {
	n.registerMemory(m, result)
	_ = n.sendControl(hostEnvelope(protocol.TurnCommitted, m, result))
}

func (n *nodeConn) registerMemory(m protocol.Message, result protocol.TurnCommittedPayload) {
	if result.MemoryWrite {
		l := n.host
		receipt := memoryReceipt{m.BotID, m.SessionID, m.TurnID, result.MessageID, m.HostEpoch}
		l.memoryCommits.Store(receipt, struct{}{})
		time.AfterFunc(time.Minute, func() { l.memoryCommits.Delete(receipt) })
	}
}

// JSON null satisfies the system-row constraint without projecting an engine switch.
func (l *hostLink) recordMemoryUpdate(ctx context.Context, t *sql.Tx, user string, m protocol.Message) bool {
	var net protocol.MemoryChangedPayload
	if !validID.MatchString(m.SessionID) || !validID.MatchString(m.TurnID) || json.Unmarshal(m.Payload, &net) != nil ||
		min(net.Added, net.Edited, net.Removed) < 0 || max(net.Added, net.Edited, net.Removed) > protocol.MaxMemoryChanges ||
		net.Added+net.Edited+net.Removed > protocol.MaxMemoryChanges || net == (protocol.MemoryChangedPayload{}) {
		return false
	}
	receipt := memoryReceipt{m.BotID, m.SessionID, m.TurnID, m.RequestID, m.HostEpoch}
	if _, ok := l.memoryCommits.LoadAndDelete(receipt); !ok {
		return false
	}
	key := digest("memory:" + m.SessionID + ":" + m.TurnID)[:32]
	res, err := t.ExecContext(ctx, `INSERT INTO session_messages(id,session_id,role,content,created_at,engine_switch,queue_input)
 SELECT $1,s.id,'system','',clock_timestamp(),'null',jsonb_build_object('memory_update',$2::jsonb)
 FROM bot_sessions s WHERE s.user_id=$3 AND s.bot_id=$4 AND s.id=$5 AND s.deleting_at IS NULL
 ON CONFLICT DO NOTHING`, key, mustJSON(net), user, m.BotID, m.SessionID)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n == 0 {
		return false
	}
	exec(ctx, t, `UPDATE event_outbox e SET payload=e.payload || jsonb_build_object('created_at',m.created_at,'memory_update',m.queue_input->'memory_update')
 FROM session_messages m WHERE m.id=$1 AND e.user_id=$2 AND e.transaction_id=pg_current_xact_id()
 AND e.type='message.created' AND e.resource_id=m.id`, key, user)
	return true
}

func (a *app) hostOwns(ctx context.Context, q querier, n *nodeConn, m protocol.Message) bool {
	l := n.host
	return exists(ctx, q, `SELECT FROM bots b JOIN agent_nodes n ON (n.user_id,n.id)=(b.user_id,b.host_node_id) JOIN users u ON u.id=b.user_id WHERE u.id=$1 AND u.subject=$2 AND u.deleted_at IS NULL AND b.id=$3 AND b.host_epoch=$4 AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND n.id=$5 AND n.connection_id=$6 AND n.online AND n.connection_expires_at>clock_timestamp()`, l.actor.UserID, l.actor.Subject, m.BotID, m.HostEpoch, l.node, n.generation)
}
func (a *app) hostUpkeep(ctx context.Context, n *nodeConn, m *protocol.Message) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	defer func() {
		if err := recover(); err != nil {
			n.host.upkeep.CompareAndDelete(m.BotID, m.RequestID)
			log.Printf("event=memory_upkeep_failed bot_id=%s error=%T", m.BotID, err)
			n.sendHost(hostEnvelope(protocol.UpkeepResult, *m, protocol.UpkeepResultPayload{}))
		}
		n.host.upkeep.CompareAndDelete(m.BotID, m)
	}()
	var start protocol.UpkeepContextPayload
	if m.SessionID != "" || m.TurnID != "" || json.Unmarshal(m.Payload, &start) != nil || start.Limit < 1 || start.Limit > 64 ||
		start.AfterMessage != "" && !validID.MatchString(start.AfterMessage) {
		return
	}
	user := n.host.actor.UserID
	var out protocol.UpkeepResultPayload
	var sources upkeepSources
	page := func(t *sql.Tx, reads *textReads) {
		sources = nil
		userLock(ctx, t, user)
		req := start
		out = protocol.UpkeepResultPayload{Messages: []json.RawMessage{}, Closures: []json.RawMessage{}, Timezone: userZone(ctx, t, user).String()}
		current, _ := n.host.upkeep.Load(m.BotID)
		if current != m || n.paused.Load() || !memoryUpkeepConfig().enabled || !a.hostOwns(ctx, t, n, *m) || !exists(ctx, t, `SELECT FROM users WHERE id=$1 AND memory_upkeep_enabled AND NOT EXISTS(SELECT FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND active_turn_id IS NOT NULL)`, user, m.BotID) {
			return
		}
		h := a.hosts(ctx, t, n.host.actor, n.host.node)[n.host.node]
		if h == nil {
			return
		}
		chat, status := h.effective(hostChat{})
		if status != "ready" {
			return
		}
		out.Chat = &protocol.TurnEngine{Engine: chat.Engine, Provider: chat.Provider, Model: chat.Model, Thinking: chat.Thinking, Speed: chat.Speed, MessageID: m.RequestID}
		out.Enabled = true
		mask := a.sourceMask(ctx, t, user)
		sources = a.upkeepMessages(ctx, t, reads, user, m.BotID, &req, &out, mask)
		if len(reads.pending) != 0 {
			return
		}
		after, _ := strconv.ParseInt(req.AfterActivity, 10, 64)
		out.Closures, after = a.upkeepClosures(ctx, t, user, m.BotID, after, mask)
		req.AfterActivity = strconv.FormatInt(after, 10)
		out.Next = mustJSON(req)
	}
	for {
		a.readWithOriginals(ctx, n.host.actor, page)
		var ticket any = m
		if len(out.Messages)+len(out.Closures) != 0 {
			if !n.host.upkeep.CompareAndSwap(m.BotID, m, m.RequestID) {
				return
			}
			ticket = m.RequestID
		}
		// send checks outside the socket lock, including after any writer wait.
		stale := false
		if n.sendHost(hostEnvelope(protocol.UpkeepResult, *m, out), func() bool {
			stale = !sources.current(ctx, a.db, user)
			current, _ := n.host.upkeep.Load(m.BotID)
			return !stale && current == ticket
		}) {
			return
		}
		// Rebuild only a revoked, never-written page, from its original cursor.
		if !stale || !n.host.upkeep.CompareAndSwap(m.BotID, ticket, m) {
			n.host.upkeep.CompareAndDelete(m.BotID, m.RequestID)
			return
		}
	}
}
func guardAgent(ctx context.Context, t *sql.Tx, user, node, key, engine string) {
	if !exists(ctx, t, `SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND host_protocol=1`, user, node) {
		return
	}
	if engine == "" {
		must(t.QueryRowContext(ctx, `SELECT engine FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3`, user, node, key).Scan(&engine))
	}
	if exists(ctx, t, `SELECT FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id) WHERE b.user_id=$1 AND b.host_node_id=$2 AND s.active_turn_id IS NOT NULL AND s.active_turn_engine=$3`, user, node, engine) {
		panic(hostError{"ACTIVE_TURNS_EXIST", node, false})
	}
	if exists(ctx, t, `SELECT FROM workers WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND status IN ('queued','running','waiting_user')`, user, node, engine) {
		panic(hostError{"ACTIVE_WORKERS_EXIST", node, false})
	}
}
