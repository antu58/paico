package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

type deviceTicket struct {
	seatID     string
	actor      actor
	node, kind string
	until      time.Time
}

type deviceSession struct {
	kind   string
	output chan protocol.Message
	done   chan struct{}
	once   sync.Once
}

func (s *deviceSession) close() {
	s.once.Do(func() { close(s.done) })
}

func sessionCapability(kind string) string {
	switch kind {
	case "terminal":
		return "supports_terminal"
	case "desktop":
		return "supports_remote_desktop"
	default:
		fail(400, "invalid session kind")
		return ""
	}
}

func (a *app) connectedDevice(ctx context.Context, p actor, node, kind string) *nodeConn {
	a.requireDevice(ctx, p, node, sessionCapability(kind))
	if a.seats != nil {
		require(!seatDraining(ctx, a.db, p.UserID, node, node), 409, "device draining")
	}
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	require(n != nil && exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND online AND connection_id=$4", p.UserID, node, p.Subject, n.generation), 409, "device offline")
	return n
}

// Browsers cannot set Authorization during a WebSocket upgrade. An authenticated
// user may obtain a short-lived, single-use ticket scoped to one device session.
func (a *app) issueDeviceTicket(w http.ResponseWriter, r *http.Request) {
	p, node, kind := who(r), r.PathValue("nodeId"), readInput(w, r).str("kind")
	n := a.connectedDevice(r.Context(), p, node, kind)
	now, key := time.Now(), id()
	until := now.Add(30 * time.Second)
	if p.Expires.Before(until) {
		until = p.Expires
	}
	a.nodesMu.Lock()
	if n.paused.Load() {
		a.nodesMu.Unlock()
		panic(devicePaused(n.name))
	}
	for id, ticket := range a.deviceTickets {
		if !ticket.until.After(now) {
			delete(a.deviceTickets, id)
		}
	}
	if len(a.deviceTickets) >= 1000 {
		a.nodesMu.Unlock()
		fail(429, "too many outstanding session tickets")
	}
	if a.deviceTickets == nil {
		a.deviceTickets = map[string]deviceTicket{}
	}
	seat := ""
	if v := currentSeat(r.Context()); v != nil {
		seat = v.AttemptID
	}
	a.deviceTickets[key] = deviceTicket{seat, p, node, kind, until}
	a.nodesMu.Unlock()
	jsonOut(w, 201, map[string]string{"ticket": key})
}

func (a *app) sessionAuth(op, kind string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Gateway-Authenticated") == "true" {
			a.auth(op, handler)(w, r)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		require(host == a.gatewayIP && r.Header.Get("X-Gateway-Service") == "skiff" && r.Header.Get("X-Gateway-Operation-ID") == op, 401, "trusted gateway required")
		key := r.URL.Query().Get("ticket")
		require(validID.MatchString(key), 401, "session ticket required")
		a.nodesMu.Lock()
		ticket, ok := a.deviceTickets[key]
		if ok && ticket.node == r.PathValue("nodeId") && ticket.kind == kind {
			delete(a.deviceTickets, key)
		} else {
			ok = false
		}
		a.nodesMu.Unlock()
		require(ok && ticket.until.After(time.Now()), 401, "invalid or expired session ticket")
		if ticket.seatID != "" {
			require(a.seatLive(r.Context(), ticket.seatID), 423, "seat_pending")
		}
		p := ticket.actor
		require(exists(r.Context(), a.db, "SELECT 1 FROM users WHERE id=$1 AND subject=$2 AND deleted_at IS NULL", p.UserID, p.Subject), 403, "user access denied")
		handler(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	}
}

func (n *nodeConn) addSession(key string, s *deviceSession) bool {
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	if n.disconnected || n.paused.Load() || len(n.sessions) >= 4 {
		return false
	}
	if n.sessions == nil {
		n.sessions = map[string]*deviceSession{}
	}
	n.sessions[key] = s
	return true
}

func (n *nodeConn) removeSession(key string) {
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	if s := n.sessions[key]; s != nil {
		s.close()
		delete(n.sessions, key)
	}
}

func (n *nodeConn) closeSessions() {
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	n.disconnected = true
	for key, ch := range n.resetPending {
		close(ch)
		delete(n.resetPending, key)
	}
	for key, pending := range n.progressPending {
		close(pending.replies)
		delete(n.progressPending, key)
	}
	for key, pending := range n.probePending {
		close(pending.replies)
		delete(n.probePending, key)
	}
	for _, s := range n.sessions {
		s.close()
	}
}

func (n *nodeConn) forwardSession(m protocol.Message) {
	n.sessionMu.Lock()
	s := n.sessions[m.SessionID]
	n.sessionMu.Unlock()
	if s == nil || (m.Type != s.kind+"_output" && m.Type != s.kind+"_close") {
		return
	}
	select {
	case s.output <- m:
	case <-s.done:
	default:
		s.close()
	}
}

func (a *app) terminalSocket(w http.ResponseWriter, r *http.Request) {
	a.deviceSocket(w, r, "terminal")
}

func (a *app) desktopSocket(w http.ResponseWriter, r *http.Request) {
	a.deviceSocket(w, r, "desktop")
}

// Rebuild login close frames so old nodes cannot forward arbitrary diagnostics.
func loginClose(m protocol.Message) protocol.Message {
	switch m.Error {
	case "", "login_forbidden", "login_timeout", "login_cancelled", "login_start_failed", "login_unavailable", "login_failed":
	default:
		m.Error = "login_failed"
	}
	return protocol.Message{Type: "terminal_close", SessionID: m.SessionID, Error: m.Error}
}

func (a *app) deviceSocket(w http.ResponseWriter, r *http.Request, kind string) {
	p, node := who(r), r.PathValue("nodeId")
	n := a.connectedDevice(r.Context(), p, node, kind)
	login := r.URL.Query().Get("login")
	if login != "" {
		require(kind == "terminal" && n.managedCLISupported && protocol.ManagedCLI(login), 400, "invalid CLI login")
	}
	key := id()
	session := &deviceSession{kind: kind, output: make(chan protocol.Message, 64), done: make(chan struct{})}
	require(n.addSession(key, session), 409, "device session limit reached")
	defer n.removeSession(key)
	// Recheck after publishing the session: a concurrent exchange either
	// sees this device as busy or fences this open before any command.
	if a.seats != nil {
		require(!seatDraining(r.Context(), a.db, p.UserID, node, node) && (n.seatID == "" || a.seatLive(r.Context(), n.seatID)), 409, "device unavailable")
	}
	ctx := context.Background()
	exec(ctx, a.db, "INSERT INTO device_session_audit(id,user_id,owner_subject,node_id,kind) VALUES($1,$2,$3,$4,$5)", key, p.UserID, p.Subject, node, kind)
	defer a.db.ExecContext(ctx, "UPDATE device_session_audit SET closed_at=now() WHERE id=$1", key)
	// Both credential paths require explicit authentication. No ambient cookie is accepted.
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, Subprotocols: []string{"binary"}}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(128 << 10)
	_ = ws.SetReadDeadline(p.Expires)
	if n.send(protocol.Message{Type: kind + "_open", Tool: login, SessionID: key, Rows: 24, Cols: 80}) != nil {
		return
	}
	defer n.sendControl(protocol.Message{Type: kind + "_close", SessionID: key})
	go func() {
		defer session.close()
		for {
			messageType, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			m := protocol.Message{SessionID: key}
			if kind == "desktop" {
				if messageType != websocket.BinaryMessage || len(data) > 64<<10 {
					return
				}
				m.Type, m.Data = "desktop_input", data
			} else {
				if messageType != websocket.TextMessage || json.Unmarshal(data, &m) != nil {
					return
				}
				m.SessionID = key
				switch m.Type {
				case "terminal_input":
					if len(m.Data) > 64<<10 {
						return
					}
				case "terminal_resize":
					if m.Rows == 0 || m.Cols == 0 || m.Rows > 1000 || m.Cols > 1000 {
						return
					}
				case "terminal_close":
					return
				default:
					return
				}
			}
			if n.send(m) != nil {
				return
			}
		}
	}()
	// The read deadline and writer timer may fire in either order.
	expire := func() {
		if login != "" {
			_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = ws.WriteJSON(loginClose(protocol.Message{SessionID: key, Error: "login_timeout"}))
		}
	}
	timeout := time.NewTimer(time.Until(p.Expires))
	defer timeout.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-session.done:
			if !time.Now().Before(p.Expires) {
				expire()
			}
			return
		case <-timeout.C:
			expire()
			return
		case <-ping.C:
			_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if ws.WriteMessage(websocket.PingMessage, nil) != nil {
				return
			}
		case m := <-session.output:
			_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if m.Type == kind+"_close" {
				if login != "" {
					m = loginClose(m)
				}
				if kind == "terminal" {
					_ = ws.WriteJSON(m)
				}
				code, message := websocket.CloseNormalClosure, ""
				if m.Error != "" {
					code, message = websocket.CloseInternalServerErr, strings.ToValidUTF8(m.Error, "")
					if len(message) > 123 {
						message = "Device session failed"
					}
				}
				_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, message))
				return
			}
			if kind == "desktop" {
				err = ws.WriteMessage(websocket.BinaryMessage, m.Data)
			} else {
				err = ws.WriteJSON(m)
			}
			if err != nil {
				return
			}
		}
	}
}
