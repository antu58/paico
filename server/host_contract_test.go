package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestWorkspaceMemoryBoundary(t *testing.T) {
	f := newCollaborationFixture(t)
	a, bot := f.a, f.bots[0]
	marker := "仅用于记忆页的标记" + bot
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
	f.tool(f.sender, "save_memory", map[string]any{"note": marker}, 403)
	must(bus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: "bot.memory.changed", UserID: f.p.UserID, ResourceType: "bot", ResourceID: bot, OccurredAt: time.Now().UTC(), Payload: json.RawMessage("{}")}))
	scan := bufio.NewScanner(res.Body)
	seen := false
	for scan.Scan() {
		check(scan.Bytes())
		if scan.Text() == "event: bot.memory.changed" && scan.Scan() {
			check(scan.Bytes())
			if bytes.Contains(scan.Bytes(), []byte(`"summary":`)) {
				t.Error("free text in save status")
			}
			seen = true
			break
		}
	}
	if !seen {
		t.Fatal("missing memory SSE")
	}
	get := hostRead(t, a)
	if !bytes.Contains(get(f.p, "bots/"+bot+"/memory", 200), []byte(marker)) {
		t.Fatal("missing control marker")
	}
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

func TestNullableUploadTarget(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "UPDATE agent_nodes SET supports_file_transfer=true WHERE user_id=$1 AND id='desk'", f.p.UserID)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	if v, ok := api.call(f.a.workspaceSnapshot, "GET", "", "", "", 200)["default_upload_node_id"]; !ok || v != nil {
		t.Error("unset preference must be null")
	}
	for range 2 {
		api.call(f.a.updateUploadTarget, "PATCH", "", `{"node_id":"desk"}`, "", 200)
	}
	f.fact(`SELECT FROM users WHERE id=$1 AND default_upload_node_id='desk'`, f.p.UserID)
	f.fact(`SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='profile.updated' HAVING count(*)=1`, f.p.UserID)
}
