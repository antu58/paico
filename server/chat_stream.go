package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/server/eventbus"
)

const (
	chatStreamBatch = 60 * time.Millisecond
	// Each Redis record is bounded (even when JSON escapes every byte). The
	// complete prefix stays in memory, not in the durable event outbox.
	chatStreamChunk = 96 << 10
	chatStreamMax   = 2 << 20 // same bound as a completed runtime reply
)

type chatStreamKey struct{ user, session, turn string }

type chatStreamPayload struct {
	SessionID string  `json:"session_id"`
	BotID     string  `json:"bot_id"`
	TurnID    string  `json:"turn_id"`
	Seq       int64   `json:"seq"`
	Delta     string  `json:"delta,omitempty"`
	Text      *string `json:"text,omitempty"`
	Status    string  `json:"status,omitempty"`
	MessageID string  `json:"message_id,omitempty"`
}

// A stream is local to the business server, which owns the turn. Redis is
// only the temporary fanout, and the publisher never runs on model I/O.
type chatStreamRegistry struct {
	mu      sync.Mutex
	streams map[chatStreamKey]*liveChatStream
}

type liveChatStream struct {
	mu       sync.Mutex
	key      chatStreamKey
	bot      string
	current  []byte // actual model prefix (including unbatched fragments)
	visible  []byte // prefix corresponding exactly to seq
	seq      int64
	replace  bool
	frozen   bool
	status   string
	message  string
	finished chan struct{}
	done     chan struct{} // publisher settled; never awaited by chat handlers
}

func (r *chatStreamRegistry) start(bus eventbus.Bus, user, bot, session, turn string) *liveChatStream {
	key := chatStreamKey{user, session, turn}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.streams == nil {
		r.streams = make(map[chatStreamKey]*liveChatStream)
	}
	if old := r.streams[key]; old != nil {
		return old
	}
	s := &liveChatStream{key: key, bot: bot, finished: make(chan struct{}), done: make(chan struct{})}
	r.streams[key] = s
	go s.run(bus, r)
	return s
}

func (r *chatStreamRegistry) get(user, session, turn string) *liveChatStream {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.streams[chatStreamKey{user, session, turn}]
}

func (r *chatStreamRegistry) finish(user, session, turn, status, message string) {
	key := chatStreamKey{user, session, turn}
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.streams[key]; s != nil {
		delete(r.streams, key)
		s.mu.Lock()
		s.status, s.message = status, message
		if status != "completed" {
			// Failure/reset must not publish any buffered stale text.
			s.current, s.visible, s.replace = nil, nil, false
		}
		close(s.finished)
		s.mu.Unlock()
	}
}

func (r *chatStreamRegistry) cancelBot(user, bot string) {
	r.mu.Lock()
	var keys []chatStreamKey
	for key, s := range r.streams {
		if key.user == user && s.bot == bot {
			keys = append(keys, key)
		}
	}
	r.mu.Unlock()
	for _, key := range keys {
		r.finish(key.user, key.session, key.turn, "canceled", "")
	}
}

// Register the stream while holding the account fence. A stop cannot miss a
// stream registered after it cleared the exact turn.
func (a *app) startChatStream(ctx context.Context, p actor, bot, session, turn string) bool {
	started := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if exists(ctx, t, `SELECT 1 FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id) WHERE s.user_id=$1 AND s.id=$2 AND s.active_turn_id=$3 AND s.bot_id=$4 AND s.status='running' AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, p.UserID, session, turn, bot) {
			a.chatStreams.start(a.liveBus, p.UserID, bot, session, turn)
			started = true
		}
	})
	return started
}

// Freeze the complete prefix (not only batches published to Redis) at the
// stop transaction's linearization point. Rollback resumes the publisher.
func (s *liveChatStream) freeze() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = true
	return string(s.current)
}
func (s *liveChatStream) unfreeze() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = false
}

func (s *liveChatStream) append(text string, replace bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "" || s.frozen {
		return
	}
	if replace {
		// Do not overwrite the visible slice while it still describes the
		// previously published sequence: it may be read by a late subscriber.
		s.current = nil
		s.replace = true
	}
	n := min(len(text), chatStreamMax-len(s.current))
	for n < len(text) && n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	s.current = append(s.current, text[:n]...)
}

func (s *liveChatStream) payload() chatStreamPayload {
	return chatStreamPayload{SessionID: s.key.session, BotID: s.bot, TurnID: s.key.turn, Seq: s.seq}
}

func (s *liveChatStream) next() (string, chatStreamPayload, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.payload()
	if s.frozen {
		return "", p, false
	}
	if s.replace || len(s.current) > len(s.visible) {
		offset := len(s.visible)
		kind := "chat.stream.delta"
		if s.replace {
			// A new assistant message (e.g. following a tool call), or a
			// failed Redis publish, requires a prefix replacement.
			kind, offset = "chat.stream.snapshot", 0
		}
		n := min(len(s.current), offset+chatStreamChunk)
		for n < len(s.current) && n > offset && !utf8.RuneStart(s.current[n]) {
			n--
		}
		if kind == "chat.stream.snapshot" {
			text := string(s.current[:n])
			p.Text = &text
			s.replace = false
		} else {
			p.Delta = string(s.current[offset:n])
		}
		s.visible = s.current[:n]
		s.seq++
		p.Seq = s.seq
		return kind, p, true
	}
	return "", p, false
}

func (s *liveChatStream) activeSnapshot() (chatStreamPayload, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "" {
		return chatStreamPayload{}, false
	}
	p := s.payload()
	text := string(s.visible)
	p.Text = &text
	return p, true
}

func (s *liveChatStream) publish(bus eventbus.Bus, kind string, p chatStreamPayload) bool {
	if bus == nil {
		return true
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return bus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: kind, UserID: s.key.user,
		ResourceType: "session", ResourceID: s.key.session, OccurredAt: time.Now().UTC(), Payload: raw}) == nil
}

func (s *liveChatStream) run(bus eventbus.Bus, registry *chatStreamRegistry) {
	defer close(s.done)
	// Loss of Pub/Sub is recoverable by prefix snapshot, never by blocking the CLI.
	if !s.publish(bus, "chat.stream.start", s.payload()) {
		s.mu.Lock()
		if s.status == "" {
			s.replace = true
		}
		s.mu.Unlock()
	}
	ticker := time.NewTicker(chatStreamBatch)
	defer ticker.Stop()
	expiry := time.NewTimer(11 * time.Minute)
	defer expiry.Stop()
	for {
		select {
		case <-ticker.C:
			if kind, p, ok := s.next(); ok && !s.publish(bus, kind, p) {
				s.mu.Lock()
				if s.status == "" {
					s.replace = true
				}
				s.mu.Unlock()
			}
		case <-expiry.C:
			registry.finish(s.key.user, s.key.session, s.key.turn, "canceled", "")
		case <-s.finished:
			// Final state is durable already. Flush at most one buffered
			// batch; the authoritative transcript replaces remaining text.
			if kind, p, ok := s.next(); ok {
				_ = s.publish(bus, kind, p)
			}
			s.mu.Lock()
			p := s.payload()
			p.Seq++
			p.Status, p.MessageID = s.status, s.message
			s.current, s.visible = nil, nil
			s.mu.Unlock()
			_ = s.publish(bus, "chat.stream.end", p)
			return
		}
	}
}

// Snapshots carry only this authenticated account's active, fenced turns.
// The sequence describes the last batched prefix precisely; pending bytes
// arrive as subsequent deltas. A durable reset/deletion excludes stale data.
func (a *app) workspaceStreams(w http.ResponseWriter, req *http.Request) {
	a.requireOwner(req)
	p, ctx := who(req), req.Context()
	a.chatStreams.mu.Lock()
	streams := make([]*liveChatStream, 0)
	for key, s := range a.chatStreams.streams {
		if key.user == p.UserID {
			streams = append(streams, s)
		}
	}
	a.chatStreams.mu.Unlock()
	list := make([]chatStreamPayload, 0, len(streams))
	for _, s := range streams {
		if exists(ctx, a.db, `SELECT 1 FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id) WHERE s.user_id=$1 AND s.id=$2 AND s.active_turn_id=$3 AND s.status='running' AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, p.UserID, s.key.session, s.key.turn) {
			if snapshot, active := s.activeSnapshot(); active {
				list = append(list, snapshot)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].SessionID < list[j].SessionID })
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 200, map[string]any{"streams": list})
}
