package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func seatCall(a *app, sid, path, body string) (int, seatView) {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = a.gatewayIP + ":1234"
	for key, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": "me", "X-Gateway-Authenticated": "true", "X-Gateway-Principal-Type": "user", "X-Gateway-Context-Version": "1", "X-Gateway-Issuer": a.issuer, "X-Gateway-Client-ID": "skiff-client", "X-User-Subject": "subject", "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339), "X-Identity-Credential-Type": "interactive", "X-Identity-Session-ID": sid, "X-Skiff-Client": "web"} {
		r.Header.Set(key, v)
	}
	if sid == "pat" {
		r.Header.Set("X-Identity-Credential-Type", "pat")
		r.Header.Del("X-Identity-Session-ID")
	}
	if sid == "duplicate" {
		r.Header.Add("X-Identity-Credential-Type", "pat")
	}
	if sid == "unknown" {
		r.Header.Del("X-Identity-Credential-Type")
	}
	w := httptest.NewRecorder()
	h := a.handler()
	for _, rt := range a.routes() {
		if rt.Method == method && rt.Path == path {
			r.Header.Set("X-Gateway-Operation-ID", rt.Op)
		}
	}
	if path == "/notifications/stream" {
		r.Header.Set("X-Gateway-Operation-ID", "streamWorkspaceEvents")
	}
	if path == "/push/v1/devices/register" {
		r.Header.Set("X-Gateway-Operation-ID", "registerPushDevice")
		r.Header.Set("X-Gateway-Service", "skiff-push-devices")
	}
	h.ServeHTTP(w, r)
	var v seatView
	if path == "/api/me" {
		var me struct{ Seat seatView }
		json.Unmarshal(w.Body.Bytes(), &me)
		v = me.Seat
	} else {
		json.Unmarshal(w.Body.Bytes(), &v)
	}
	if w.Code >= 500 {
		panic(w.Body.String())
	}
	return w.Code, v
}
func TestSeatManagedCloudExcluded(t *testing.T) {
	a := platformTestApp(t)
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 2, nil }}
	var ids []string
	for _, sid := range []string{"phone", "desktop"} {
		code, v := seatCall(a, sid, "/api/me", "")
		if code != 200 || v.Status != "active" {
			t.Fatal(code, v)
		}
		ids = append(ids, v.AttemptID)
	}
	p := actor{Subject: "subject"}
	p.UserID, _ = a.account(t.Context(), p.Subject)
	key := id()
	t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", key)
	srv := httptest.NewServer(a.handler())
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/internal/v1/managed-host", http.Header{managedHeader: {signedHost(key, p, "cloud-1", "", time.Now().Add(time.Minute).Unix())}})
	must(err)
	defer func() {
		ws.Close()
		queueEventually(t, func() bool {
			return !exists(t.Context(), a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='cloud-1' AND online", p.UserID)
		})
	}()
	must(ws.WriteJSON(managedRegister(p.UserID, "cloud-1")))
	readHostRegistration(t, ws)
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", RunnerBusy: true}))
	if readAgentProbeFrame(t, ws).Type != "heartbeat" {
		t.Fatal("managed host did not stay online")
	}
	if !exists(t.Context(), a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='cloud-1' AND device_type='cloud' AND online", p.UserID) {
		t.Fatal("not online")
	}
	for _, sid := range []string{"phone", "desktop"} {
		code, v := seatCall(a, sid, "/api/v1/seats", "")
		if code != 200 || v.Status != "active" || v.Used != 2 {
			t.Fatal(code, v)
		}
	}
	_, v := seatCall(a, "third", "/api/v1/seats", "")
	if v.Used != 2 || len(v.Devices) != 2 || v.Status != "pending" {
		t.Fatal(v)
	}
	for _, d := range v.Devices {
		if d.ID != ids[0] && d.ID != ids[1] {
			t.Fatal("managed host counted")
		}
	}
}

func TestSeatRunnerHandoff(t *testing.T) {
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	revoked := make(chan string, 2)
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 2, nil }, revoke: func(_ context.Context, s seatSession) error { revoked <- s.SID; return nil }}
	_, old := seatCall(a, "runner", "/api/me", "")
	user, _ := a.account(t.Context(), "subject")
	f := agentProbeFixture{a: a, p: actor{Subject: "subject", UserID: user, Expires: time.Now().Add(time.Hour)}}
	headers := func(op string) http.Header {
		h := f.headers("subject", op)
		h.Set("X-Identity-Credential-Type", "interactive")
		h.Set("X-Identity-Session-ID", "runner")
		h.Set("X-Gateway-Client-ID", "skiff-client")
		return h
	}
	srv := httptest.NewServer(a.handler())
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/node", headers("nodeSocket"))
	must(err)
	defer ws.Close()
	must(ws.WriteJSON(protocol.Message{Type: "register", HostProtocol: 1, NodeVersion: currentTestNode, NodeID: "laptop", UserID: user, Name: "Laptop", Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	reg := readHostRegistration(t, ws)
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", RunnerBusy: true}))
	if readAgentProbeFrame(t, ws).Type != "heartbeat" {
		t.Fatal("heartbeat")
	}
	_, v := seatCall(a, "other", "/api/me", "")
	if v.Used != 2 || v.Status != "active" {
		t.Fatal(v)
	}
	_, pending := seatCall(a, "incoming", "/api/me", "")
	if len(pending.Devices) != 2 || !pending.Devices[1].Busy || pending.Devices[1].Recommended {
		t.Fatal(pending)
	}
	_, v = seatCall(a, "incoming", "/api/v1/seats/swap", fmt.Sprintf(`{"attempt_id":%q,"seat_id":%q}`, pending.AttemptID, old.AttemptID))
	drain := readAgentProbeFrame(t, ws)
	if v.Waiting == nil || drain.Type != "seat_drain" || drain.RequestID != v.Waiting.Reservation {
		t.Fatal(v, drain.Type)
	}
	req, err := http.NewRequest("POST", srv.URL+"/api/v1/nodes/laptop/renew-connection", strings.NewReader(fmt.Sprintf(`{"connection_id":%q}`, reg.ConnectionID)))
	must(err)
	req.Header = headers("renewNodeConnection")
	req.Header.Set("X-User-Token-Expires-At", time.Now().Add(2*time.Hour).Format(time.RFC3339))
	res, err := srv.Client().Do(req)
	must(err)
	res.Body.Close()
	if res.StatusCode != 204 {
		t.Fatal(res.StatusCode)
	}
	if !seatDraining(t.Context(), a.db, user, "laptop", "laptop") {
		t.Fatal("missing admission fence")
	}
	ack := protocol.Message{Type: "seat_health", Status: "idle", RequestID: id(), ConnectionID: reg.ConnectionID}
	must(ws.WriteJSON(ack))
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", RunnerBusy: true}))
	readAgentProbeFrame(t, ws)
	if _, v = seatCall(a, "incoming", "/api/v1/seats", ""); v.Status != "pending" {
		t.Fatal("stale receipt admitted")
	}
	ack.RequestID = drain.RequestID
	must(ws.WriteJSON(ack))
	var closeErr *websocket.CloseError
	must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
	if err = ws.ReadJSON(&reg); !errors.As(err, &closeErr) || closeErr.Text != "evicted_after_drain" {
		t.Fatal(err)
	}
	if _, v = seatCall(a, "incoming", "/api/v1/seats", ""); v.Status != "active" || v.ActivationID == "" {
		t.Fatal(v)
	}
	select {
	case s := <-revoked:
		if s != "runner" {
			t.Fatal(s)
		}
	case <-time.After(time.Second):
		t.Fatal("no revocation")
	}
}

func TestSeatWorkload(t *testing.T) {
	a := platformTestApp(t)
	key := id() + id()
	push, revoke := false, false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/limit":
			json.NewEncoder(w).Encode(map[string]int{"limit": 1})
		case "/oauth2/token":
			user, _, ok := r.BasicAuth()
			if !ok || user != "skiff-seat-revoker" || r.FormValue("resource") != a.issuer+"/internal/sessions" || r.FormValue("scope") != "identity.sessions.revoke:skiff-client:"+a.issuer+"/api/skiff" {
				t.Error("wrong scope")
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": id(), "expires_in": 60})
		case "/internal/sessions/revoke":
			var v map[string]string
			must(json.NewDecoder(r.Body).Decode(&v))
			if v["subject"] != "subject" || v["client_id"] != "skiff-client" || v["resource"] != a.issuer+"/api/skiff" || v["family_id"] != "old" {
				t.Error("wrong family")
			}
			revoke = true
			json.NewEncoder(w).Encode(map[string]string{"status": "revoked"})
		case "/v1/devices/register":
			fmt.Fprint(w, `{"device":{"device_id":"phone"}}`)
		case "/v1/devices/phone":
			push = r.Method == "DELETE" && r.Header.Get("X-User-Subject") == "subject"
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	t.Setenv("SEAT_LIMIT_URL", s.URL+"/limit")
	t.Setenv("SEAT_LIMIT_SECRET", key)
	t.Setenv("SEAT_REVOKE_SECRET", id()+id())
	t.Setenv("SEAT_REVOKE_URL", s.URL+"/internal/sessions/revoke")
	t.Setenv("FILE_IDENTITY_URL", s.URL)
	t.Setenv("PUSH_SERVICE_URL", s.URL)
	a.configureSeats(t.Context())
	_, old := seatCall(a, "old", "/api/me", "")
	if c, _ := seatCall(a, "old", "/push/v1/devices/register", "{}"); c != 200 {
		t.Fatal(c)
	}
	_, v := seatCall(a, "new", "/api/me", "")
	_, v = seatCall(a, "new", "/api/v1/seats/swap", fmt.Sprintf(`{"attempt_id":%q,"seat_id":%q}`, v.AttemptID, old.AttemptID))
	if v.Status != "active" || !revoke || !push {
		t.Fatal(v.Status, revoke, push)
	}
}

func TestSeatTransfer(t *testing.T) {
	a := platformTestApp(t)
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 2, nil }, revoke: func(context.Context, seatSession) error { return nil }}
	_, web := seatCall(a, "web", "/api/me", "")
	if c, _ := seatCall(a, "phone", "/api/v1/nodes/register-device", `{"name":"Phone","node_id":"phone","device_type":"ios","supports_file_transfer":true}`); c != 200 {
		t.Fatal(c)
	}
	user, _ := a.account(t.Context(), "subject")
	a.nodes[nodeKey(user, "phone")] = &nodeConn{}
	body := fmt.Sprintf(`{"target_node_id":"phone","file_name":"file.txt","file_size":0,"sha256":%q}`, digest(""))
	if c, _ := seatCall(a, "web", "/api/v1/transfers", body); c != 201 {
		t.Fatal(c)
	}
	_, v := seatCall(a, "new", "/api/me", "")
	if len(v.Devices) != 2 || !v.Devices[0].Busy || !v.Devices[1].Busy || v.Devices[0].Recommended || v.Devices[1].Recommended {
		t.Fatal(v)
	}
	_, v = seatCall(a, "new", "/api/v1/seats/swap", fmt.Sprintf(`{"attempt_id":%q,"seat_id":%q}`, v.AttemptID, web.AttemptID))
	if v.Waiting == nil {
		t.Fatal(v)
	}
	if c, _ := seatCall(a, "web", "/api/v1/transfers", body); c != 409 {
		t.Fatal(c)
	}
	a.transferMu.Lock()
	clear(a.transferEntries)
	a.transferMu.Unlock()
	if _, v = seatCall(a, "new", "/api/v1/seats", ""); v.Status != "active" {
		t.Fatal(v)
	}
}

func TestStreamProxyAbort(t *testing.T) {
	const ready = "event: ready\ndata: {}\n\n"
	abort := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ready)
		http.NewResponseController(w).Flush()
		select {
		case <-abort:
			panic(http.ErrAbortHandler)
		case <-r.Context().Done():
		}
	}))
	defer up.Close()
	target, err := url.Parse(up.URL)
	must(err)
	// Same proxy and recovery boundary as /notifications/stream with seats enabled.
	proxy := httputil.NewSingleHostReverseProxy(target)
	var logs bytes.Buffer
	core := httptest.NewUnstartedServer(recoverHTTP(proxy))
	core.Config.ErrorLog = log.New(&logs, "", 0)
	core.Start()
	defer core.Close()
	core.Client().Timeout = 3 * time.Second
	res, err := core.Client().Get(core.URL + "/notifications/stream")
	must(err)
	close(abort)
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	core.Close()
	if res.StatusCode != 200 || string(body) != ready || err == nil || strings.Contains(logs.String(), "superfluous") {
		t.Fatalf("aborted stream: status=%d body=%q err=%v log=%q", res.StatusCode, body, err, logs.String())
	}
}

func TestSeatLeaseAndStream(t *testing.T) {
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 2, nil }, revoke: func(context.Context, seatSession) error { return nil }}
	_, first := seatCall(a, "first", "/api/me", "")
	seatCall(a, "second", "/api/me", "")
	ctx := t.Context()
	exec(ctx, a.db, "UPDATE device_seats SET last_used_at=now()-interval '2 hours' WHERE sid='first'")
	server := httptest.NewServer(a.handler())
	defer server.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/seats/stream", nil)
	must(err)
	f := agentProbeFixture{a: a, p: actor{Expires: time.Now().Add(time.Hour)}}
	req.Header = f.headers("subject", "streamSeat")
	req.Header.Set("X-Identity-Credential-Type", "interactive")
	req.Header.Set("X-Identity-Session-ID", "third")
	req.Header.Set("X-Gateway-Client-ID", "skiff-client")
	client := server.Client()
	client.Timeout = 6 * time.Second
	res, err := client.Do(req)
	must(err)
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(res.StatusCode)
	}
	scan := bufio.NewScanner(res.Body)
	read := func() seatView {
		for scan.Scan() {
			if data, ok := strings.CutPrefix(scan.Text(), "data: "); ok {
				var v seatView
				must(json.Unmarshal([]byte(data), &v))
				return v
			}
		}
		t.Fatal(scan.Err())
		return seatView{}
	}
	pending := read()
	if pending.Status != "pending" || pending.Devices[0].Connected || pending.Devices[0].ID != first.AttemptID {
		t.Fatal(pending)
	}
	exec(ctx, a.db, "UPDATE device_seats SET last_used_at=now()-interval '13 hours' WHERE sid='first'")
	got := read()
	if got.Status != "active" || got.AttemptID != pending.AttemptID || got.ActivationID == "" || got.Used != 2 {
		t.Fatal(got)
	}
	_, v := seatCall(a, "fourth", "/api/v1/seats", "")
	for _, d := range v.Devices {
		if d.ID == first.AttemptID {
			t.Fatal("expired candidate")
		}
	}
}

func TestSeatAbandonedDrain(t *testing.T) {
	a := platformTestApp(t)
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 1, nil }}
	_, old := seatCall(a, "old", "/api/me", "")
	exec(t.Context(), a.db, "UPDATE device_seats SET runner_busy=true WHERE sid='old'")
	_, pending := seatCall(a, "pending", "/api/me", "")
	_, v := seatCall(a, "pending", "/api/v1/seats/swap", fmt.Sprintf(`{"attempt_id":%q,"seat_id":%q}`, pending.AttemptID, old.AttemptID))
	if v.Waiting == nil {
		t.Fatal(v)
	}
	exec(t.Context(), a.db, "UPDATE device_seats SET last_used_at=now()-interval '10 minutes' WHERE sid='pending'")
	_, newAttempt := seatCall(a, "other", "/api/me", "")
	if len(newAttempt.Devices) != 1 || newAttempt.Devices[0].ID != old.AttemptID {
		t.Fatal("abandoned reservation still blocks the device")
	}
}

func TestSeatAdmission(t *testing.T) {
	for _, limit := range []int{2, 4, 20} {
		a := platformTestApp(t)
		a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return limit, nil }}
		for _, s := range []string{"", "duplicate", "unknown"} {
			if code, _ := seatCall(a, s, "/api/me", ""); code != 401 {
				t.Fatal(s, code)
			}
		}
		if code, v := seatCall(a, "pat", "/api/me", ""); code != 200 || v.Status != "" {
			t.Fatal(code, v)
		}
		var wg sync.WaitGroup
		results := make(chan seatView, limit+2)
		for i := range limit + 2 {
			wg.Go(func() { _, v := seatCall(a, fmt.Sprint(i), "/api/me", ""); results <- v })
		}
		wg.Wait()
		close(results)
		n := 0
		for v := range results {
			if v.Status == "active" {
				n++
			} else if v.Status != "pending" || len(v.Devices) != limit {
				t.Fatal(v)
			}
		}
		if n != limit {
			t.Fatal(n)
		}
		_, v := seatCall(a, "another", "/api/me", "")
		_, again := seatCall(a, "another", "/api/v1/seats", "")
		if v.AttemptID != again.AttemptID || v.Used != limit {
			t.Fatal(v, again)
		}
		for _, path := range []string{"/api/v1/workspace", "/ws/node", "/push/v1/devices/register", "/notifications/stream", "/api/v1/nodes/{nodeId}/renew-connection", "/api/v1/nodes/{nodeId}/session-ticket"} {
			body := ""
			if strings.Contains(path, "/nodes/") || strings.HasPrefix(path, "/push") {
				body = "{}"
			}
			if code, _ := seatCall(a, "another", path, body); code != 423 {
				t.Fatal(path, code)
			}
		}
	}
}
func TestSeatCancelAndStaleReceipt(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	var revoked []string
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 20, nil }, revoke: func(_ context.Context, s seatSession) error { revoked = append(revoked, s.SID); return nil }}
	_, old := seatCall(a, "old", "/api/me", "")
	for i := range 19 {
		seatCall(a, fmt.Sprint(i), "/api/me", "")
	}
	exec(ctx, a.db, "UPDATE device_seats SET runner_busy=true WHERE sid='old'")
	user, _ := a.account(ctx, "subject")
	for _, sid := range []string{"choice", "draining"} {
		_, pending := seatCall(a, sid, "/api/v1/seats", "")
		if pending.Status != "pending" || pending.Used != 20 || len(pending.Devices) != 20 {
			t.Fatal(pending.Status)
		}
		var reservation string
		if sid == "draining" {
			_, v := seatCall(a, sid, "/api/v1/seats/swap", fmt.Sprintf(`{"attempt_id":%q,"seat_id":%q}`, pending.AttemptID, old.AttemptID))
			reservation = v.Waiting.Reservation
		}
		for range 2 {
			if code, _ := seatCall(a, sid, "/api/v1/seats/cancel", fmt.Sprintf(`{"attempt_id":%q}`, pending.AttemptID)); code != 204 {
				t.Fatal(code)
			}
		}
		if reservation != "" {
			a.decideSeat(ctx, actor{UserID: user}, nil, "seatReady", nil, reservation)
		}
		if c, v := seatCall(a, sid, "/api/me", ""); c != 200 || v.Status != "cancelled" {
			t.Fatal(c, v)
		}
	}
	if fmt.Sprint(revoked) != "[choice draining]" || !exists(ctx, a.db, "SELECT FROM device_seats WHERE sid='old' AND seat_state='active' AND waiting_for IS NULL AND runner_busy") {
		t.Fatal(revoked)
	}
}

func TestSeatRecommendation(t *testing.T) {
	group := []seatDevice{{Kind: "desktop"}, {Kind: "tablet", Connected: true}, {Kind: "phone", Busy: true}, {Kind: "web"}}
	rankSeats(group)
	if group[2].Kind != "desktop" || !group[2].Recommended || group[3].Recommended {
		t.Fatal(group)
	}
	v := []seatDevice{{Kind: "desktop"}, {Kind: "phone", Connected: true}, {Kind: "web"}, {Kind: "tablet", Busy: true}, {Kind: "desktop", Connected: true}, {Kind: "phone", LastUsed: time.Now()}}
	rankSeats(v)
	for i, d := range v {
		if d.Recommended != (i < 3) || i < 3 && d.Kind != []string{"web", "phone", "phone"}[i] {
			t.Fatal(v)
		}
	}
}
func TestSeatSwap(t *testing.T) {
	for _, action := range []string{"direct", "drain", "upgrade", "cancel", "cancel-login"} {
		t.Run(action, func(t *testing.T) {
			a := platformTestApp(t)
			limit := 2
			var revoked []string
			a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return limit, nil }, revoke: func(_ context.Context, s seatSession) error { revoked = append(revoked, s.SID); return nil }}
			call := func(sid, path, body string) seatView {
				t.Helper()
				c, v := seatCall(a, sid, "/api/v1/seats"+path, body)
				if c != 200 && c != 204 {
					t.Fatal(c, v)
				}
				return v
			}
			old := call("old", "", "")
			call("other", "", "")
			ctx := context.Background()
			if action != "direct" {
				exec(ctx, a.db, "UPDATE device_seats SET runner_busy=true WHERE sid='old'")
			}
			pending := call("new", "", "")
			swap := fmt.Sprintf(`{"attempt_id":%q,"seat_id":%q}`, pending.AttemptID, old.AttemptID)
			cancel := fmt.Sprintf(`{"attempt_id":%q}`, pending.AttemptID)
			var v seatView
			if action != "cancel-login" {
				v = call("new", "/swap", swap)
				if action != "direct" && (v.Waiting == nil || v.Status != "pending") {
					t.Fatal(v)
				}
			}
			if strings.HasPrefix(action, "cancel") {
				for range 2 {
					call("new", "/cancel", cancel)
				}
			} else if action == "upgrade" {
				limit = 4
			}
			exec(ctx, a.db, "UPDATE device_seats SET runner_busy=false,runner_idle=true WHERE sid='old'")
			got := call("new", "", "")
			switch action {
			case "cancel", "cancel-login":
				if got.Status != "cancelled" || fmt.Sprint(revoked) != "[new]" || call("old", "", "").Status != "active" {
					t.Fatal(got, revoked)
				}
			case "upgrade":
				if got.Status != "active" || len(revoked) > 0 || call("old", "", "").Status != "active" {
					t.Fatal(got, revoked)
				}
			default:
				if got.Status != "active" || got.ActivationID == "" || got.ActivationID != call("new", "/swap", swap).ActivationID || fmt.Sprint(revoked) != "[old]" {
					t.Fatal(got, revoked)
				}
				if old := call("old", "", ""); old.Status != "evicted" || old.Reason != map[string]string{"direct": "evicted_by_swap", "drain": "evicted_after_drain"}[action] {
					t.Fatal(old)
				}
			}
		})
	}
}
