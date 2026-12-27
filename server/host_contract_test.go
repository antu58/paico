package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

// Exercise the exported routes with an already authenticated actor.
func hostRead(t *testing.T, a *app) func(actor, string, int) []byte {
	mux := http.NewServeMux()
	for _, r := range a.routes() {
		if r.Method == "GET" {
			mux.HandleFunc(r.Method+" "+r.Path, r.Handler)
		}
	}
	return func(p actor, path string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/"+path, nil).WithContext(context.WithValue(t.Context(), contextKey{}, p))
		w := httptest.NewRecorder()
		recoverHTTP(mux).ServeHTTP(w, req)
		if w.Code != status {
			t.Errorf("GET %s: got %d want %d", path, w.Code, status)
		}
		return w.Body.Bytes()
	}
}

func TestExactClientMessage(t *testing.T) {
	f := newCollaborationFixture(t)
	get := hostRead(t, f.a)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	path := "sessions/" + f.origin + "/messages?client_message_id="
	for _, bad := range []string{"", "%00", "+a", "a+", "%FF", "%ZZ", strings.Repeat("a", 129), "x&message_limit=1", "x&before_cursor=", "x&client_message_id=x"} {
		var invalid struct{ Code string }
		must(json.Unmarshal(get(f.p, path+bad, 400), &invalid))
		if invalid.Code != "INVALID_INPUT" && invalid.Code != "INVALID_CLIENT_MESSAGE_ID" {
			t.Fatal(invalid)
		}
	}
	get(f.p, "sessions/"+id()+"/messages?client_message_id=x", 404)
	for _, other := range []actor{{UserID: id(), Subject: id()}, {UserID: f.p.UserID, Subject: id()}} {
		get(other, path+"x", 404)
	}
	key := "查 +/&" + strings.Repeat("x", 121)
	lookup := func() []map[string]any {
		t.Helper()
		var page struct {
			Items []map[string]any `json:"items"`
			More  *bool            `json:"has_more"`
		}
		d := json.NewDecoder(bytes.NewReader(get(f.p, path+url.QueryEscape(key), 200)))
		d.DisallowUnknownFields()
		if d.Decode(&page) != nil || page.Items == nil || page.More == nil || *page.More || len(page.Items) > 1 {
			t.Error("not an exact receipt page")
		}
		return page.Items
	}
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','unrelated')`, id(), f.origin)
	if len(lookup()) != 0 {
		t.Fatal("expected miss")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { lookup() })
	}
	sent := api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(map[string]string{"session_id": api.session, "client_message_id": key, "message": "check"})), "", 202)
	wg.Wait()
	items := lookup()
	if len(items) != 1 || items[0]["id"] != sent["message_id"] || items[0]["client_message_id"] != key || items[0]["content"] != "check" {
		t.Fatal("wrong message")
	}
	f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 HAVING count(*)=2`, f.origin)
}

func TestMemoryUpdateHistory(t *testing.T) {
	f, _, _ := personalFixture(t)
	db, ctx, user := f.a.db, f.ctx, f.p.UserID
	frame := protocol.Message{RequestID: id(), BotID: f.bots[0], SessionID: f.origin, TurnID: f.turn}
	var l hostLink
	publish := func(payload string) {
		frame.Payload = json.RawMessage(payload)
		tx(ctx, db, func(q *sql.Tx) { l.recordMemoryUpdate(ctx, q, user, frame) })
	}
	const payload = `{"added":1,"edited":1,"removed":2,"body":"private-marker","entry_id":"private-id"}`
	publish(payload) // No committed reply.
	exec(ctx, db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,created_at) VALUES($1,$2,$3,'assistant','reply',clock_timestamp())`, frame.RequestID, f.origin, f.turn)
	l.memoryCommits.Store(memoryReceipt{frame.BotID, frame.SessionID, frame.TurnID, frame.RequestID, frame.HostEpoch}, struct{}{})
	for _, raw := range []string{`{}`, `{"added":-1}`, `{"edited":17}`, `{"added":"x"}`} {
		publish(raw)
	}
	if exists(ctx, db, "SELECT FROM session_messages WHERE session_id=$1 AND role='system'", f.origin) {
		t.Fatal("invalid change")
	}
	get := hostRead(t, f.a)
	exec(ctx, db, "UPDATE bot_sessions SET unread_count=2,last_message_preview='reply' WHERE id=$1", f.origin)
	var base struct{ Cursor string }
	var delta struct {
		Sessions []struct {
			ID      string
			Preview string   `json:"last_message_preview"`
			Unread  int      `json:"unread_count"`
			Turn    string   `json:"active_turn_id"`
			Changed []string `json:"changed_message_ids"`
		}
	}
	must(json.Unmarshal(get(f.p, "workspace?message_limit=2&history_id="+f.origin, 200), &base))
	publish(payload)
	publish(payload)
	const net = `{"added":1,"edited":1,"removed":2}`
	key := digest("memory:" + f.origin + ":" + f.turn)[:32]
	raw := get(f.p, "sessions/"+f.origin+"/messages", 200)
	var history struct{ Items []map[string]any }
	must(json.Unmarshal(raw, &history))
	if len(history.Items) != 3 || history.Items[1]["id"] != frame.RequestID {
		t.Fatal("order or duplicate")
	}
	row := history.Items[2]
	if row["id"] != key || row["session_id"] != f.origin || row["status"] != "sent" || row["role"] != "system" || row["engine_switch"] != nil || row["content"] != "" || string(mustJSON(row["memory_update"])) != net {
		t.Fatal("wrong capsule")
	}
	for _, path := range []string{"sessions/" + f.origin + "/messages?message_limit=1", "workspace?message_limit=1&history_id=" + f.origin, "workspace/delta?domains=sessions&message_limit=1&since=" + url.QueryEscape(base.Cursor)} {
		body := get(f.p, path, 200)
		if !bytes.Contains(body, []byte(key)) || !bytes.Contains(body, []byte("memory_update")) || bytes.Contains(body, []byte("private-")) {
			t.Fatal("unsafe or missing history", path)
		}
		if strings.HasPrefix(path, "workspace/delta") {
			must(json.Unmarshal(body, &delta))
		}
	}
	if len(delta.Sessions) != 1 || delta.Sessions[0].ID != f.origin {
		t.Fatal("wrong delta session")
	}
	got := delta.Sessions[0]
	if len(got.Changed) != 1 || got.Changed[0] != key {
		t.Fatal("wrong memory change set")
	}
	if got.Preview != "reply" || got.Unread != 2 || got.Turn != f.turn {
		t.Fatal("memory changed session state")
	}
	f.fact(`SELECT FROM event_outbox WHERE user_id=$1 AND type='message.created' AND resource_id=$2
 AND payload=jsonb_build_object('session_id',$3::text,'operation','insert','role','system','created_at',(SELECT created_at FROM session_messages WHERE id=$2),'memory_update',$4::jsonb)
 HAVING count(*)=1`, user, key, f.origin, net)
}

func assertNoMemoryRoutes(t *testing.T, a *app, p actor, bot, marker string) {
	t.Helper()
	mux := http.NewServeMux()
	for _, r := range a.routes() {
		mux.HandleFunc(r.Method+" "+r.Path, r.Handler)
	}
	for _, suffix := range []string{"/memory", "/memory?entry_id=" + id(), "/memory/entries"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"} {
			body := bytes.NewReader(mustJSON(map[string]string{"content": marker}))
			req := httptest.NewRequest(method, "/api/v1/bots/"+bot+suffix, body)
			w := httptest.NewRecorder()
			recoverHTTP(mux).ServeHTTP(w, req.WithContext(context.WithValue(t.Context(), contextKey{}, p)))
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), marker) {
				t.Errorf("%s memory route returned %d or exposed private content", method, w.Code)
			}
		}
	}
}

func TestWorkspaceMemoryBoundary(t *testing.T) {
	f := newCollaborationFixture(t)
	a, bot := f.a, f.bots[0]
	marker := "只留在派派记忆里的标记" + bot
	check := func(raw []byte) {
		t.Helper()
		for _, field := range []string{marker, `"memory":`, `"memory_change":`, `"last_memory_upkeep_at":`, `"memory_entries":`, `"memory_url":`, `"memory_hash":`} {
			if bytes.Contains(raw, []byte(field)) {
				t.Error("private memory in public projection")
			}
		}
	}
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer func() { log.SetOutput(previous); check(logs.Bytes()) }()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	bus, hub := &eventbus.Memory{}, &notification.Hub{}
	a.liveBus = bus
	go hub.Run(ctx, bus)
	queueEventually(t, hub.Ready)
	svc := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) { return f.p.UserID, f.p.Expires, true }}
	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
	must(err)
	res, err := srv.Client().Do(req)
	must(err)
	defer res.Body.Close()
	f.tool(f.sender, "remember_fact", map[string]any{"fact": marker}, 403)
	must(bus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: "bot.memory.changed", UserID: f.p.UserID, ResourceType: "bot", ResourceID: bot, OccurredAt: time.Now().UTC(), Payload: mustJSON(map[string]string{"summary": marker})}))
	must(bus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: "bot.updated", UserID: f.p.UserID, ResourceType: "bot", ResourceID: bot, OccurredAt: time.Now().UTC(), Payload: json.RawMessage("{}")}))
	scan := bufio.NewScanner(res.Body)
	seen := false
	for scan.Scan() {
		check(scan.Bytes())
		if scan.Text() == "event: bot.memory.changed" {
			t.Fatal("obsolete memory event reached a client")
		}
		if scan.Text() == "event: bot.updated" && scan.Scan() {
			check(scan.Bytes())
			if bytes.Contains(scan.Bytes(), []byte(`"summary":`)) {
				t.Error("free text in save status")
			}
			seen = true
			break
		}
	}
	if !seen {
		t.Fatal("missing bot update")
	}
	get := hostRead(t, a)
	assertNoMemoryRoutes(t, a, f.p, bot, marker)
	snapshot := get(f.p, "workspace?message_limit=1&history_id="+f.origin, 200)
	var full struct{ Cursor string }
	must(json.Unmarshal(snapshot, &full))
	for _, raw := range [][]byte{snapshot, get(f.p, "workspace", 200), get(f.p, "workspace/delta?since="+url.QueryEscape(full.Cursor)+"&domains=bots&message_limit=1&history_id="+f.origin, 200), get(f.p, "bots", 200), get(f.p, "bots/"+bot, 200)} {
		if !bytes.Contains(raw, []byte(bot)) {
			t.Error("missing bot projection")
		}
		check(raw)
	}
	check(many(ctx, a.db, "SELECT type,payload FROM event_outbox WHERE user_id=$1", f.p.UserID))
}

func TestLegacySourceTags(t *testing.T) {
	a := app{sourceSecret: strings.Repeat("Z", 32)}
	user := strings.Repeat("a", 32)
	const value = "legacy synthetic source"
	// Frozen v1 tag generated before separating the Core key derivation.
	legacy := secretTag{Prefix: "57e2ec099114a8c621f5fe5515511b398f3f13c783d9beb317459d1f474512e7", Full: "fe640c43fdf19951b1060f720b389710b68fff417f5b1c82b74462fd7a971f49", Size: len(value)}
	tags := sourceTags{legacy.Prefix: {legacy}}
	if !tags.contains(a.sourceKey(user), value) || tags.contains(a.sourceKey(strings.Repeat("b", 32)), value) {
		t.Fatal("legacy source tag scope changed")
	}
}
