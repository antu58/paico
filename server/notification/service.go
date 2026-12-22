// Package notification owns live account subscriptions, not business state.
package notification

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

type Hub struct {
	Push  *PushDispatcher // set once before Run
	mu    sync.Mutex
	ready bool
	users map[string]map[chan eventbus.Event]bool // per-connection chat-stream opt-in
}

func (h *Hub) Ready() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ready
}

func (h *Hub) setReady(ready bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ready = ready
	if !ready {
		for _, clients := range h.users {
			for client := range clients {
				close(client)
			}
		}
		h.users = nil
	}
}

func (h *Hub) subscribe(user string, chatStream ...bool) (<-chan eventbus.Event, func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready {
		return nil, nil, false
	}
	if h.users == nil {
		h.users = make(map[string]map[chan eventbus.Event]bool)
	}
	if h.users[user] == nil {
		h.users[user] = make(map[chan eventbus.Event]bool)
	}
	client := make(chan eventbus.Event, 128)
	h.users[user][client] = len(chatStream) > 0 && chatStream[0]
	return client, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.remove(user, client)
	}, true
}

// remove is called under mu. Overflow disconnects the slow client, rather
// than leaving it silently stale.
func (h *Hub) remove(user string, client chan eventbus.Event) {
	if _, ok := h.users[user][client]; ok {
		delete(h.users[user], client)
		close(client)
		if len(h.users[user]) == 0 {
			delete(h.users, user)
		}
	}
}

func (h *Hub) deliver(e eventbus.Event) {
	switch e.Type {
	case "memory.save.status":
		var p eventbus.MemorySaveStatus
		if json.Unmarshal(e.Payload, &p) != nil {
			return
		}
		switch p.Status {
		case "saving", "saved", "noop", "rejected", "idle":
		default:
			return
		}
		if p.Operation != "add" && p.Operation != "update" && p.Operation != "forget" {
			p.Operation = ""
		}
		e.Payload, _ = json.Marshal(p)
	case "bot.memory.changed":
		e.Payload = json.RawMessage("{}")
	}
	h.Push.Enqueue(e)
	if strings.HasPrefix(e.Type, "presence.browser.") {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for client, chatStream := range h.users[e.UserID] {
		if strings.HasPrefix(e.Type, "chat.stream.") && !chatStream {
			continue // Older clients would reload the full workspace per token.
		}
		select {
		case client <- e:
		default:
			h.remove(e.UserID, client)
		}
	}
}

func (h *Hub) Run(ctx context.Context, bus eventbus.Bus) {
	for attempt := 1; ctx.Err() == nil; attempt++ {
		started := time.Now()
		subCtx, cancel := context.WithCancel(ctx)
		events, err := bus.Subscribe(subCtx)
		if err == nil {
			h.setReady(true)
			for e := range events {
				h.deliver(e)
			}
		}
		cancel()
		h.setReady(false)
		if ctx.Err() == nil {
			category := "stream_closed"
			if err != nil {
				category = "subscribe_failed"
			}
			log.Printf("event=notification_bus class=%s attempt=%d elapsed_ms=%d", category, attempt, time.Since(started).Milliseconds())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

type Authenticate func(*http.Request) (userID string, expiry time.Time, ok bool)

// GatewayAuth accepts the same trusted, single-valued identity context as the
// business REST API. The caller cannot specify its recipient in a query.
func GatewayAuth(db *sql.DB, gatewayIP, issuer string) Authenticate {
	return func(r *http.Request) (string, time.Time, bool) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		header := func(key string) string {
			values := r.Header.Values(key)
			if len(values) == 1 {
				return values[0]
			}
			return ""
		}
		expiry, err := time.Parse(time.RFC3339Nano, header("X-User-Token-Expires-At"))
		subject := header("X-User-Subject")
		if host != gatewayIP || header("X-Gateway-Service") != "skiff" ||
			header("X-Gateway-Operation-ID") != "streamWorkspaceEvents" ||
			header("X-Gateway-Authenticated") != "true" ||
			header("X-Gateway-Context-Version") != "1" ||
			header("X-Gateway-Principal-Type") != "user" ||
			header("X-Gateway-Issuer") != issuer ||
			subject == "" || err != nil || !expiry.After(time.Now()) {
			return "", time.Time{}, false
		}
		var userID string
		// /api/me initializes the personal workspace before stream subscription.
		err = db.QueryRowContext(r.Context(), "SELECT id FROM users WHERE subject=$1 AND deleted_at IS NULL", subject).Scan(&userID)
		return userID, expiry, err == nil
	}
}

type Service struct {
	DB           *sql.DB
	Hub          *Hub
	Authenticate Authenticate
	CheckDB      func(context.Context) error
	Heartbeat    time.Duration
	MaxLifetime  time.Duration
	PresenceBus  eventbus.Bus
}

func (s Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if !s.Hub.Ready() || (s.CheckDB != nil && s.CheckDB(r.Context()) != nil) {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /notifications/stream", s.stream)
	return mux
}

var browserSessionID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var eventID = regexp.MustCompile(`^[0-9]+$`)
var eventType = regexp.MustCompile(`^[a-z][a-z0-9_.]+$`)

func supportsChatStream(r *http.Request) bool {
	for _, value := range r.Header.Values("X-Skiff-Notification-Features") {
		for _, feature := range strings.Split(value, ",") {
			if strings.TrimSpace(feature) == "chat-stream-v1" {
				return true
			}
		}
	}
	return false
}

func (s Service) stream(w http.ResponseWriter, r *http.Request) {
	user, expiry, ok := s.Authenticate(r)
	if !ok || user == "" {
		http.Error(w, "trusted gateway user required", http.StatusUnauthorized)
		return
	}
	events, unsubscribe, ok := s.Hub.subscribe(user, supportsChatStream(r))
	if !ok {
		http.Error(w, "notification unavailable", http.StatusServiceUnavailable)
		return
	}
	defer unsubscribe()
	var viewGeneration string
	if s.DB != nil {
		ids := strings.Split(r.Header.Get("X-Skiff-View"), ":")
		if len(ids) == 3 && browserSessionID.MatchString(ids[0]) && browserSessionID.MatchString(ids[1]) && browserSessionID.MatchString(ids[2]) {
			_, err := s.DB.ExecContext(r.Context(), `INSERT INTO notification_views(user_id,installation,scene,generation,connected_until)
       VALUES($1,$2,$3,$4,now()+interval '30 seconds') ON CONFLICT(user_id,installation,scene) DO UPDATE SET generation=excluded.generation,
       seq=0,visible_session_id=NULL,valid_until=NULL,connected_until=excluded.connected_until`, user, ids[0], ids[1], ids[2])
			if err == nil {
				defer func() {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					_, _ = s.DB.ExecContext(ctx, "DELETE FROM notification_views WHERE user_id=$1 AND generation=$2", user, ids[2])
				}()
				viewGeneration = ids[2]
			}
		}
	}
	maxLifetime := s.MaxLifetime
	if maxLifetime <= 0 {
		maxLifetime = 5 * time.Minute
	}
	deadline := time.Now().Add(maxLifetime)
	if expiry.Before(deadline) {
		deadline = expiry
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	browserID, name := r.Header.Get("X-Skiff-Browser-Id"), r.Header.Get("X-Skiff-Browser-Name")
	osVersion := protocol.CleanOSVersion(r.Header.Get("X-Skiff-Browser-OS"))
	var presence func(string)
	if s.PresenceBus != nil && browserSessionID.MatchString(browserID) && len(name) > 0 && len(name) <= 128 {
		name = strings.ReplaceAll(name, " / ", " · ")
		var random [16]byte
		_, _ = rand.Read(random[:])
		generation := hex.EncodeToString(random[:])
		created := time.Now().UTC()
		presence = func(action string) {
			payload, _ := json.Marshal(map[string]any{"name": name, "generation": generation, "created_at": created, "os_version": osVersion})
			now := time.Now().UTC()
			pubCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			_ = s.PresenceBus.Publish(pubCtx, eventbus.Event{ID: fmt.Sprint(now.UnixNano()), Type: "presence.browser." + action, UserID: user, ResourceType: "node", ResourceID: "browser-" + browserID, OccurredAt: now, Payload: payload})
		}
		presence("connected")
		defer func() { time.AfterFunc(3*time.Second, func() { presence("disconnected") }) }()
	}
	heartbeat := s.Heartbeat
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	send := func(frame string) bool {
		_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprint(w, frame); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	// Subscribe before authoritative synchronization. Redis Pub/Sub has no
	// replay; ready v1 requests recovery, i.e. delta or a full snapshot.
	if !send("event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n") {
		return
	}
	if viewGeneration != "" && strings.Contains(r.Header.Get("X-Skiff-Notification-Features"), "notice-v1") {
		for _, e := range recentNotices(ctx, s.DB, user) {
			data, err := json.Marshal(e)
			if err != nil || !send(fmt.Sprintf("id: %s\nevent: %s\ndata: %s\n\n", e.ID, e.Type, data)) {
				return
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if viewGeneration != "" {
				_, _ = s.DB.ExecContext(ctx, "UPDATE notification_views SET connected_until=now()+interval '30 seconds' WHERE user_id=$1 AND generation=$2", user, viewGeneration)
			}
			if presence != nil {
				presence("heartbeat")
			}
			if !send(": keepalive\n\n") {
				return
			}
		case e, open := <-events:
			if !open || ctx.Err() != nil {
				return
			}
			if e.UserID != user || !eventID.MatchString(e.ID) || !eventType.MatchString(e.Type) {
				continue
			}
			data, err := json.Marshal(e)
			if err != nil || !send(fmt.Sprintf("id: %s\nevent: %s\ndata: %s\n\n", e.ID, e.Type, data)) {
				return
			}
		}
	}
}
