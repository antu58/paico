package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

var seatClient = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func seatPost(ctx context.Context, target, bearer string, in, out any) error {
	req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(mustJSON(in)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := seatClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("seat service unavailable")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(out)
}

func (a *app) configureSeats(ctx context.Context) {
	endpoint, secret := os.Getenv("SEAT_LIMIT_URL"), os.Getenv("SEAT_LIMIT_SECRET")
	revokeURL, key := os.Getenv("SEAT_REVOKE_URL"), os.Getenv("SEAT_REVOKE_SECRET")
	if endpoint == "" && secret == "" && revokeURL == "" && key == "" {
		return
	}
	if endpoint == "" || revokeURL == "" || len(secret) < 32 || len(key) < 32 || key == secret {
		log.Fatal("incomplete seat service configuration")
	}
	a.seats = &seatPolicy{
		limit: func(ctx context.Context, p actor) (int, error) {
			var out struct{ Limit int }
			err := seatPost(ctx, endpoint, secret, map[string]string{"user_id": p.UserID, "subject": p.Subject}, &out)
			return out.Limit, err
		},
		revoke: func(ctx context.Context, s seatSession) error {
			resource := a.issuer + "/api/skiff"
			// Never reuse a bearer across target client scopes.
			token, err := new(attachmentIdentity).workloadToken(ctx, "skiff-seat-revoker", a.issuer+"/internal/sessions", "identity.sessions.revoke:"+s.Client+":"+resource, key)
			if err != nil {
				return err
			}
			var out struct{ Status string }
			if seatPost(ctx, revokeURL, token, map[string]string{"subject": s.Subject, "client_id": s.Client, "resource": resource, "family_id": s.SID}, &out) != nil || out.Status != "revoked" {
				return errors.New("session not revoked")
			}
			return nil
		},
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rows, err := a.db.QueryContext(ctx, "SELECT id FROM device_seats WHERE revoke_pending ORDER BY last_used_at LIMIT 100")
				if err != nil {
					continue
				}
				var ids []string
				for rows.Next() {
					var id string
					if rows.Scan(&id) == nil {
						ids = append(ids, id)
					}
				}
				rows.Close()
				for _, id := range ids {
					a.finishRevoke(ctx, id)
				}
			}
		}
	}()
}

// A terminal row is a durable retry record. A network failure cannot reopen
// the family or reverse the committed exchange.
func (a *app) finishRevoke(ctx context.Context, id string) {
	var s seatSession
	if a.db.QueryRowContext(ctx, `SELECT sid,client_id,subject,push_device FROM device_seats d JOIN users u ON u.id=d.user_id WHERE d.id=$1 AND revoke_pending`, id).Scan(&s.SID, &s.Client, &s.Subject, &s.Push) != nil {
		return
	}
	if a.seats.revoke(ctx, s) != nil {
		return
	}
	if s.Push != "" {
		req, err := http.NewRequestWithContext(ctx, "DELETE", os.Getenv("PUSH_SERVICE_URL")+"/v1/devices/"+url.PathEscape(s.Push)+"?app_id=skiff", nil)
		if err != nil {
			return
		}
		req.Header.Set("X-Gateway-Authenticated", "true")
		req.Header.Set("X-Gateway-Issuer", a.issuer)
		req.Header.Set("X-User-Subject", s.Subject)
		req.Header.Set("X-User-Token-Expires-At", time.Now().Add(time.Minute).Format(time.RFC3339))
		resp, err := seatClient.Do(req)
		if err != nil {
			return
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 && resp.StatusCode != 404 {
			return
		}
	}
	_, _ = a.db.ExecContext(ctx, "UPDATE device_seats SET revoke_pending=false,push_device='' WHERE id=$1", id)
}

func (a *app) seatProxy(w http.ResponseWriter, r *http.Request) {
	push := strings.HasPrefix(r.URL.Path, "/push/")
	origin := "http://skiff-notification:8080"
	if push {
		origin = os.Getenv("PUSH_SERVICE_URL")
	}
	target, err := url.Parse(origin)
	require(err == nil && target.Host != "", 503, "upstream unavailable")
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = seatClient.Transport
	v := currentSeat(r.Context())
	if push {
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/push")
		r.URL.RawPath = ""
		if v != nil && r.URL.Path == "/v1/devices/register" {
			proxy.ModifyResponse = func(res *http.Response) error {
				if res.StatusCode != 200 {
					return nil
				}
				b, err := io.ReadAll(io.LimitReader(res.Body, 65536))
				res.Body.Close()
				if err != nil {
					return err
				}
				res.Body = io.NopCloser(bytes.NewReader(b))
				var data struct {
					Device struct {
						ID string `json:"device_id"`
					}
				}
				if json.Unmarshal(b, &data) != nil || data.Device.ID == "" {
					return errors.New("missing device binding")
				}
				_, err = a.db.ExecContext(r.Context(), `UPDATE device_seats SET push_device=CASE WHEN id=$2 THEN $3 ELSE '' END WHERE user_id=$1 AND (id=$2 OR push_device=$3)`, who(r).UserID, v.AttemptID, data.Device.ID)
				return err
			}
		}
	} else if v != nil {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		wake, stop := a.seats.watch(v.AttemptID)
		defer stop()
		require(a.seatLive(ctx, v.AttemptID), 401, "seat ended")
		go func() {
			select {
			case <-ctx.Done():
			case <-wake:
				cancel()
			}
		}()
		r = r.WithContext(ctx)
	}
	proxy.ServeHTTP(w, r)
}
func (a *app) seatLive(ctx context.Context, id string) bool {
	var live bool
	return a.db.QueryRowContext(ctx, "SELECT seat_state<>'released' FROM device_seats WHERE id=$1", id).Scan(&live) == nil && live
}

func (a *app) seatSignal(t *sql.Tx, user string, d seatDevice, kind string) {
	if d.node == "" {
		return
	}
	onTransactionCommit(t, func() {
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(user, d.node)]
		a.nodesMu.Unlock()
		if n == nil || n.seatID != d.ID {
			return
		}
		if kind == "seat_resume" || kind == "seat_drain" {
			if d.Kind != "desktop" {
				return
			}
			a.signalFence(n, kind, d.reservation)
		} else {
			_ = n.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, kind), time.Now().Add(time.Second))
			n.ws.Close()
		}
	})
}

// A late post-commit hook or registration must not replace a newer fence.
func (a *app) signalFence(n *nodeConn, kind, reservation string) {
	n.commandMu.Lock()
	defer n.commandMu.Unlock()
	var current string
	if !n.registered || a.db.QueryRow("SELECT reservation_id FROM device_seats WHERE id=$1 AND seat_state<>'released'", n.seatID).Scan(&current) != nil {
		return
	}
	if kind == "seat_drain" {
		reservation = current
	} else if current != "" {
		return
	}
	if reservation != "" {
		_ = n.sendControl(protocol.Message{Type: kind, RequestID: reservation, ConnectionID: n.generation})
	}
}

func seatDraining(ctx context.Context, q querier, user, source, target string) bool {
	return exists(ctx, q, "SELECT FROM device_seats WHERE user_id=$1 AND node_id IN ($2,$3) AND seat_state='draining'", user, source, target)
}
