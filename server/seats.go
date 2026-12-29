package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type seatPolicy struct {
	mu      sync.Mutex
	changes map[string]*seatChange
	limit   func(context.Context, actor) (int, error)
	revoke  func(context.Context, seatSession) error
}
type seatChange struct {
	ch   chan struct{}
	refs int
}

func (s *seatPolicy) watch(attempt string) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changes == nil {
		s.changes = make(map[string]*seatChange)
	}
	c := s.changes[attempt]
	if c == nil {
		c = &seatChange{ch: make(chan struct{})}
		s.changes[attempt] = c
	}
	c.refs++
	return c.ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		c.refs--
		if c.refs == 0 && s.changes[attempt] == c {
			delete(s.changes, attempt)
		}
	}
}

func (s *seatPolicy) notify(attempt string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.changes[attempt]; c != nil {
		delete(s.changes, attempt)
		close(c.ch)
	}
}

type seatSession struct{ SID, Client, Subject, Push string }
type seatDevice struct {
	ID                            string    `json:"seat_id"`
	Kind                          string    `json:"kind"`
	Name                          string    `json:"name"`
	State                         string    `json:"seat_state"`
	LastUsed                      time.Time `json:"last_used_at"`
	Connected                     bool      `json:"connected"`
	Busy                          bool      `json:"busy"`
	Recommended                   bool      `json:"recommended"`
	node, waitingFor, reservation string
	idle                          bool
}
type seatWait struct {
	ID          string `json:"seat_id"`
	Name        string `json:"name"`
	Reservation string `json:"reservation_id"`
}
type seatView struct {
	Status       string       `json:"status"`
	AttemptID    string       `json:"attempt_id"`
	ActivationID string       `json:"activation_id,omitempty"`
	Reason       string       `json:"reason,omitempty"`
	Limit        int          `json:"limit"`
	Used         int          `json:"used"`
	Devices      []seatDevice `json:"devices"`
	Waiting      *seatWait    `json:"waiting,omitempty"`
}
type seatKey struct{}

func currentSeat(ctx context.Context) *seatView { s, _ := ctx.Value(seatKey{}).(*seatView); return s }

func rankSeats(rows []seatDevice) {
	rank := func(d seatDevice) int {
		switch {
		case d.Busy:
			return 3
		case d.Kind == "desktop" && d.Connected:
			return 3
		case d.Kind == "desktop":
			return 2
		case d.Connected:
			return 1
		default:
			return 0
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i], rows[j]
		if rank(x) != rank(y) {
			return rank(x) < rank(y)
		}
		return x.LastUsed.Before(y.LastUsed)
	})
	for i, d := range rows {
		rows[i].Recommended = i < 3 && rank(d) < 3
	}
}

func seatLabel(r *http.Request, op string) (kind, name string) {
	switch singleHeader(r, "X-Skiff-Client") {
	case "android", "ios":
		kind = "phone"
		if singleHeader(r, "X-Skiff-Device-Kind") == "tablet" {
			kind = "tablet"
		}
	case "desktop", "server":
		kind = "desktop"
	default:
		kind = "web"
	}
	if op == "nodeSocket" {
		kind = "desktop"
	}
	name = strings.TrimSpace(singleHeader(r, "X-Skiff-Device-Name"))
	if name == "" || len(name) > 128 {
		name = map[string]string{"phone": "手机", "tablet": "平板", "web": "Web", "desktop": "电脑"}[kind]
	}
	return
}

func (a *app) admitSeat(w http.ResponseWriter, r *http.Request, op string) (*http.Request, bool) {
	typ, sid := singleHeader(r, "X-Identity-Credential-Type"), singleHeader(r, "X-Identity-Session-ID")
	if typ == "pat" && len(r.Header.Values("X-Identity-Session-ID")) == 0 {
		return r, true
	}
	client := singleHeader(r, "X-Gateway-Client-ID")
	require(typ == "interactive" && sid != "" && client != "" && len(sid) <= 256 && !strings.ContainsAny(sid+client, ", \t*"), 401, "invalid session")
	var action input
	if op == "swapSeat" || op == "cancelSeat" {
		action = readInput(w, r)
		require(action.str("attempt_id") != "", 400, "attempt required")
	}
	v := a.seatState(r, op, action)
	switch op {
	case "me", "readSeat", "streamSeat", "cancelSeat", "logoutSeat", "swapSeat":
	default:
		if v.Status != "active" {
			if v.Status == "pending" {
				jsonOut(w, 423, map[string]string{"code": "seat_pending", "error": "seat_pending"})
			} else {
				jsonOut(w, 401, map[string]string{"code": v.Reason})
			}
			return r, false
		}
	}
	return r.WithContext(context.WithValue(r.Context(), seatKey{}, &v)), true
}

func bindSeat(ctx context.Context, t *sql.Tx, seat, node, name string, mobile bool) bool {
	result, err := t.ExecContext(ctx, `UPDATE device_seats SET node_id=$2,name=$3,
 kind=CASE WHEN NOT $4 THEN 'desktop' WHEN kind='tablet' THEN kind ELSE 'phone' END,
 runner_idle=false WHERE id=$1 AND seat_state<>'released' AND node_id IN ('',$2)`, seat, node, name, mobile)
	must(err)
	n, err := result.RowsAffected()
	must(err)
	return n == 1
}

func (a *app) resumeSeat(ctx context.Context, t *sql.Tx, user string, d seatDevice) {
	exec(ctx, t, `UPDATE device_seats SET seat_state='active',waiting_for=NULL,reservation_id='',runner_idle=false WHERE id=$1`, d.ID)
	a.seatSignal(t, user, d, "seat_resume")
}

func (a *app) occupied(ctx context.Context, t *sql.Tx, user string) []seatDevice {
	rows, err := t.QueryContext(ctx, `SELECT id,kind,name,seat_state,last_used_at,last_used_at>now()-interval '75 seconds',runner_busy,node_id,coalesce(waiting_for,''),reservation_id,runner_idle FROM device_seats WHERE user_id=$1 AND seat_state<>'released' ORDER BY id`, user)
	must(err)
	defer rows.Close()
	var list []seatDevice
	for rows.Next() {
		var d seatDevice
		must(rows.Scan(&d.ID, &d.Kind, &d.Name, &d.State, &d.LastUsed, &d.Connected, &d.Busy, &d.node, &d.waitingFor, &d.reservation, &d.idle))
		list = append(list, d)
	}
	must(rows.Err())
	sending := map[string]bool{}
	a.transferMu.Lock()
	for _, entry := range a.transferEntries {
		if entry.UserID == user && entry.seatID != "" && entry.active() {
			sending[entry.seatID] = true
		}
	}
	a.transferMu.Unlock()
	live := list[:0]
	for _, d := range list {
		d.Busy = d.Busy || sending[d.ID]
		// Mobile and Web transfers have no desktop runner to acknowledge a fence.
		if d.Kind != "desktop" {
			d.idle = true
		}
		if d.waitingFor != "" && !exists(ctx, t, `SELECT FROM device_seats WHERE id=$1 AND user_id=$2 AND seat_state='released' AND reason='' AND last_used_at>now()-interval '5 minutes'`, d.waitingFor, user) {
			a.resumeSeat(ctx, t, user, d)
			d.waitingFor, d.reservation, d.State = "", "", "active"
		}
		if d.node != "" {
			a.nodesMu.Lock()
			n := a.nodes[nodeKey(user, d.node)]
			a.nodesMu.Unlock()
			if n != nil && n.seatID == d.ID {
				n.sessionMu.Lock()
				d.Busy = d.Busy || len(n.sessions) > 0
				n.sessionMu.Unlock()
			}
			d.Busy = d.Busy || a.updateBusy(ctx, t, user, d.node)
		}
		if !d.Busy && d.State == "active" && time.Since(d.LastUsed) > 12*time.Hour {
			onTransactionCommit(t, func() { a.seats.notify(d.ID) })
			exec(ctx, t, "UPDATE device_seats SET seat_state='released',activation_id='',id=$2,node_id='' WHERE id=$1", d.ID, id())
			continue
		}
		live = append(live, d)
	}
	return live
}

// All admission decisions, including cancellation and the runner idle receipt,
// linearize under the same lock as dispatch. A released, never activated row
// is a pending attempt; a terminal reason fences even a still-valid old token.
func (a *app) seatState(r *http.Request, op string, action input) seatView {
	return a.decideSeat(r.Context(), who(r), r, op, action, "")
}

// A runner can only settle the reservation already bound to its connection.
// It cannot create, renew or replace the waiting login.
func (a *app) decideSeat(ctx context.Context, p actor, r *http.Request, op string, action input, reservation string) seatView {
	v := seatView{Status: "pending", Devices: []seatDevice{}}
	var release string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		var sid, client string
		if r != nil {
			sid, client = singleHeader(r, "X-Identity-Session-ID"), singleHeader(r, "X-Gateway-Client-ID")
			switch op {
			case "me", "readSeat", "swapSeat", "streamSeat", "cancelSeat", "logoutSeat":
			default:
				err := t.QueryRowContext(ctx, `UPDATE device_seats SET last_used_at=now() WHERE user_id=$1 AND sid=$2 AND client_id=$3 AND seat_state<>'released' AND last_used_at>now()-interval '12 hours' RETURNING id,activation_id`, p.UserID, sid, client).Scan(&v.AttemptID, &v.ActivationID)
				if err == nil {
					v.Status = "active"
					return
				}
				require(err == sql.ErrNoRows, 503, "seat unavailable")
			}
		}
		list := a.occupied(ctx, t, p.UserID)
		v.Used = len(list)
		if r == nil {
			for _, d := range list {
				if d.reservation == reservation && d.waitingFor != "" {
					v.AttemptID = d.waitingFor
					break
				}
			}
			if v.AttemptID == "" {
				return
			}
		} else {
			kind, name := seatLabel(r, op)
			err := t.QueryRowContext(ctx, `INSERT INTO device_seats(user_id,sid,client_id,id,kind,name) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(user_id,sid) DO UPDATE SET last_used_at=now() WHERE device_seats.client_id=excluded.client_id
 RETURNING id,activation_id,reason`, p.UserID, sid, client, id(), kind, name).Scan(&v.AttemptID, &v.ActivationID, &v.Reason)
			require(err != sql.ErrNoRows, 401, "session mismatch")
			must(err)
		}
		if action != nil {
			require(action.str("attempt_id") == v.AttemptID, 409, "stale login")
		}
		if v.Reason != "" {
			v.Status = "evicted"
			if v.Reason == "cancelled" {
				v.Status = "cancelled"
			}
			require(op != "swapSeat", 409, "login ended")
			return
		}
		if v.ActivationID != "" {
			v.Status = "active"
		}
		var target *seatDevice
		for i, d := range list {
			if d.waitingFor == v.AttemptID {
				target = &list[i]
				v.Waiting = &seatWait{d.ID, d.Name, d.reservation}
			}
			if d.State == "active" && d.ID != v.AttemptID && (op == "readSeat" || v.Status == "pending") {
				v.Devices = append(v.Devices, d)
			}
		}
		resume := func() {
			if target == nil {
				return
			}
			a.resumeSeat(ctx, t, p.UserID, *target)
			v.Waiting = nil
		}
		end := func(d seatDevice, reason string) {
			release = d.ID
			onTransactionCommit(t, func() { a.seats.notify(d.ID) })
			exec(ctx, t, `UPDATE device_seats SET seat_state='released',reason=$2,activation_id='',waiting_for=NULL,reservation_id='',revoke_pending=true WHERE id=$1`, d.ID, reason)
			if d.node != "" && d.Kind == "desktop" {
				a.nodesMu.Lock()
				n := a.nodes[nodeKey(p.UserID, d.node)]
				a.nodesMu.Unlock()
				if n != nil && n.seatID == d.ID || n == nil && !exists(ctx, t, "SELECT FROM device_seats WHERE user_id=$1 AND node_id=$2 AND seat_state<>'released'", p.UserID, d.node) {
					a.stopWorkers(ctx, t, p.UserID, "device_revoked", "w.node_id=$2", d.node)
				}
			}
			a.seatSignal(t, p.UserID, d, reason)
		}
		if op == "cancelSeat" || op == "logoutSeat" {
			require(op != "cancelSeat" || v.Status == "pending", 409, "already activated")
			resume()
			d := seatDevice{ID: v.AttemptID}
			for _, row := range list {
				if row.ID == v.AttemptID {
					d = row
				}
			}
			end(d, "cancelled")
			v.Status = "cancelled"
			return
		}
		if r == nil && (target == nil || !target.idle || target.Busy) {
			return
		}
		limit, err := a.seats.limit(ctx, p)
		if r == nil && (err != nil || limit <= 0) {
			return
		}
		require(err == nil && limit > 0, 503, "seat limit unavailable")
		v.Limit = limit
		if v.Status == "active" {
			rankSeats(v.Devices)
			return
		}
		activate := func() {
			v.ActivationID = id()
			onTransactionCommit(t, func() { a.seats.notify(v.AttemptID) })
			v.Status = "active"
			v.Waiting = nil
			v.Devices = []seatDevice{}
			v.Used++
			exec(ctx, t, "UPDATE device_seats SET seat_state='active',activation_id=$2 WHERE id=$1", v.AttemptID, v.ActivationID)
		}
		if v.Used < limit {
			resume()
			activate()
			return
		}
		rankSeats(v.Devices)
		if op == "swapSeat" {
			selected := action.str("seat_id")
			if target != nil {
				require(target.ID == selected, 409, "already waiting")
			} else {
				for i, d := range v.Devices {
					if d.ID == selected {
						target = &v.Devices[i]
						break
					}
				}
				require(target != nil, 409, "seat unavailable")
				if !target.Busy {
					end(*target, "evicted_by_swap")
					v.Used--
					activate()
					return
				}
				target.reservation = id()
				exec(ctx, t, `UPDATE device_seats SET seat_state='draining',reservation_id=$2,waiting_for=$3,runner_idle=false WHERE id=$1`, target.ID, target.reservation, v.AttemptID)
				v.Waiting = &seatWait{target.ID, target.Name, target.reservation}
				v.Devices = []seatDevice{}
				a.seatSignal(t, p.UserID, *target, "seat_drain")
				return
			}
		}
		if target != nil && target.idle && !target.Busy {
			end(*target, "evicted_after_drain")
			v.Used--
			activate()
		}
	})
	if release != "" {
		a.finishRevoke(context.WithoutCancel(ctx), release)
	}
	return v
}

func (a *app) seatHTTP(w http.ResponseWriter, r *http.Request) {
	v := currentSeat(r.Context())
	require(v != nil, 404, "seats disabled")
	if v.Status == "cancelled" && r.Method == "POST" {
		w.WriteHeader(204)
		return
	}
	jsonOut(w, 200, v)
}
func (a *app) seatStream(w http.ResponseWriter, r *http.Request) {
	v := currentSeat(r.Context())
	require(v != nil, 404, "seats disabled")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	var last string
	for {
		wake, stop := a.seats.watch(v.AttemptID)
		data := string(mustJSON(v))
		frame := ": keepalive\n\n"
		if data != last {
			frame = "event: seat\ndata: " + data + "\n\n"
			last = data
		}
		if _, err := fmt.Fprint(w, frame); err != nil || http.NewResponseController(w).Flush() != nil || v.Reason != "" {
			stop()
			return
		}
		delay := 15 * time.Second
		if v.Status == "pending" {
			delay = 2 * time.Second
		}
		select {
		case <-r.Context().Done():
			stop()
			return
		case <-wake:
		case <-time.After(delay):
		}
		stop()
		if time.Now().After(who(r).Expires) {
			return
		}
		next := a.seatState(r, "streamSeat", nil)
		v = &next
	}
}
