package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	pushsdk "github.com/antu58/paico/third_party/network-base-push-sdk"
	_ "github.com/lib/pq"
)

func event(kind, resource, payload string) eventbus.Event {
	return eventbus.Event{ID: "123", Type: kind, UserID: "internal-user", ResourceType: resource, ResourceID: "resource", Payload: json.RawMessage(payload), OccurredAt: time.Now()}
}

func TestPushCandidateAllowlist(t *testing.T) {
	for _, tc := range []struct {
		kind, resource, payload string
		want                    bool
	}{
		{"message.created", "message", `{"operation":"insert","role":"assistant"}`, false},
		{"message.created", "message", `{"operation":"insert","role":"user"}`, false},
		{"message.created", "message", `{"operation":"update","role":"assistant"}`, false},
		{"question.updated", "session", `{"needs_you":true}`, false},
		{"question.updated", "session", `{"needs_you":false}`, false},
		{"question.updated", "item", `{"operation":"update"}`, false},
		{"worker.updated", "worker", `{"operation":"update"}`, false},
		{"worker.updated", "worker", `{"operation":"delete"}`, false},
		{"collaboration.updated", "collaboration", `{"operation":"update"}`, false},
		{"task.updated", "task", `{"operation":"update"}`, false},
		{"notification.created", "notification", `{"status":"pending"}`, false},
		{"notification.updated", "notification", `{"status":"pending"}`, false},
		{"toast", "schedule", `{"kind":"schedule.failed"}`, false},
		{"toast", "bot", `{"kind":"bot.delete"}`, false},
		{"connector.updated", "connector", `{"status":"error"}`, false},
		{"connector.updated", "connector", `{"status":"connected"}`, false},
		{"question.updated", "session", `{"decision_status":"pending","decision_id":"card","revision":1}`, true},
		{"question.updated", "session", `{"decision_status":"accepted","decision_id":"card","revision":2}`, false},
		{"chat.stream.start", "session", `{}`, false},
		{"chat.stream.delta", "session", `{}`, false},
		{"chat.stream.end", "session", `{}`, false},
		{"presence.browser.heartbeat", "node", `{}`, false},
		{"message.created", "message", `{"role":"system","memory_update":{"added":1,"edited":0,"removed":0}}`, false},
		{"memory.save.future", "session", `{"status":"pending","needs_you":true}`, false},
		{"node.updated", "node", `{}`, false},
		{"session.updated", "session", `{}`, false},
		{"transfer.updated", "transfer", `{}`, false},
	} {
		t.Run(tc.kind+tc.payload, func(t *testing.T) {
			_, got := candidate(event(tc.kind, tc.resource, tc.payload))
			if got != tc.want {
				t.Fatalf("candidate = %v want %v", got, tc.want)
			}
		})
	}
}

func TestDecisionCopy(t *testing.T) {
	for _, tc := range []struct{ deployment, preferred, title, body string }{
		{"zh-CN", "", "派派协作", "有一项决定需要你确认。"},
		{"en-US", "", "PaiCo", "A decision needs your attention."},
		{"en-US", "zh-Hans", "派派协作", "有一项决定需要你确认。"},
		{"zh-CN", "en-GB", "PaiCo", "A decision needs your attention."},
	} {
		t.Setenv("PAICO_DEFAULT_LOCALE", tc.deployment)
		title, body := decisionCopy(tc.preferred)
		req := pushRequest(pushCandidate{}, pushNotice{title: title, body: body, deviceLocale: tc.preferred == ""}, "")
		if (len(req.TemplateVars) > 0) != (tc.preferred == "") || req.Title != tc.title || req.Body != tc.body {
			t.Fatal("account override must be final")
		}
		if title != tc.title || body != tc.body {
			t.Fatalf("incorrect decision copy %s %s", tc.deployment, tc.preferred)
		}
	}
}

func TestPushRequestPrivacyAndContract(t *testing.T) {
	t.Setenv("PAICO_DEFAULT_LOCALE", "zh-CN")
	c, ok := candidate(event("question.updated", "session", `{"decision_status":"pending","decision_id":"card","revision":1,"title":"Bearer fake-secret","message":"super private text","retry_payload":{"password":"secret"}}`))
	if !ok {
		t.Fatal("expected candidate")
	}
	bot, session := strings.Repeat("a", 32), strings.Repeat("b", 32)
	req := pushRequest(c, pushNotice{body: strings.Repeat("测", 150), bot: bot, session: session}, "identity-subject")
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "internal-user") || len([]rune(req.Body)) != 100 {
		t.Fatal("unexpected sensitive or long content")
	}
	if req.Title != "派派协作" || req.DeepLink != "skiff://bot/"+bot+"/session/"+session || req.CollapseKey != "session:"+session || req.IdempotencyKey != "skiff:question.updated:123" || req.TTLSeconds != 3600 || !reflect.DeepEqual(req.UserIDs, []string{"identity-subject"}) || len(req.SuppressIfActivePlatforms) != 0 {
		t.Fatalf("wrong contract: %+v", req)
	}
	invalid := pushRequest(c, pushNotice{body: "派派协作", bot: "invalid/path", session: session}, "identity-subject")
	if invalid.DeepLink != "skiff://home" {
		t.Fatal("invalid deep link")
	}
}

func TestPushClientCredentialPrecedence(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	type auth struct{ bearer, key string }
	seen := make(chan auth, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req pushsdk.SendRequest
		if r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&req) != nil || req.AppID != "skiff" {
			t.Error("wrong SDK request")
		}
		seen <- auth{r.Header.Get("Authorization"), r.Header.Get("X-Push-App-Key")}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	env := map[string]string{"PUSH_SERVICE_URL": srv.URL, "PUSH_K8S_TOKEN_FILE": tokenFile, "PUSH_APP_KEY": "app", "PUSH_SERVICE_TOKEN": "static"}
	get := func(k string) string { return env[k] }
	send := func(want auth) {
		t.Helper()
		c, err := PushClient(get)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Send(context.Background(), pushsdk.SendRequest{UserIDs: []string{"subject"}}); err != nil {
			t.Fatal(err)
		}
		if got := <-seen; got != want {
			t.Error("wrong credential mode")
		}
	}
	send(auth{bearer: "Kubernetes first"})
	client, err := PushClient(get)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Send(context.Background(), pushsdk.SendRequest{}); err != nil {
		t.Fatal(err)
	}
	<-seen
	if err = os.WriteFile(tokenFile, []byte("rotated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(tokenFile, time.Now(), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Send(context.Background(), pushsdk.SendRequest{}); err != nil {
		t.Fatal(err)
	}
	if (<-seen).bearer != "Kubernetes rotated" {
		t.Fatal("token rotation not read")
	}
	delete(env, "PUSH_K8S_TOKEN_FILE")
	send(auth{key: "app"})
	delete(env, "PUSH_APP_KEY")
	send(auth{bearer: "Bearer static"})
	delete(env, "PUSH_SERVICE_TOKEN")
	if _, err := PushClient(get); err == nil {
		t.Fatal("missing credential accepted")
	}
	delete(env, "PUSH_SERVICE_URL")
	if c, err := PushClient(get); err != nil || c != nil {
		t.Fatal("disabled mode failed")
	}
}

func TestSubjectCacheTTLAndBound(t *testing.T) {
	var calls atomic.Int32
	cache := subjectCache{entries: make(map[string]subjectEntry), capacity: 1, ttl: 10 * time.Millisecond, lookup: func(_ context.Context, id string) (string, error) { calls.Add(1); return "subject-" + id, nil }}
	ctx := context.Background()
	for _, id := range []string{"first", "first", "second"} {
		got, err := cache.subject(ctx, id)
		if err != nil || got != "subject-"+id {
			t.Fatal("lookup failed")
		}
	}
	if calls.Load() != 2 || len(cache.entries) != 1 {
		t.Fatal("cache bound or reuse failed")
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := cache.subject(ctx, "first"); err != nil || calls.Load() != 3 {
		t.Fatal("expired entry not refreshed")
	}
}

type blockedSender struct {
	started chan struct{}
	release chan struct{}
}

func (s blockedSender) Send(ctx context.Context, req pushsdk.SendRequest) (pushsdk.MessageResponse, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
	case <-s.release:
	}
	return pushsdk.MessageResponse{}, errors.New("unavailable")
}

func TestPushQueueDoesNotBlockSSE(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sender := blockedSender{make(chan struct{}, 1), make(chan struct{})}
	defer close(sender.release)
	d := &PushDispatcher{queue: make(chan pushCandidate, 1), sender: sender, resolve: func(context.Context, pushCandidate) (pushNotice, error) { return pushNotice{body: "通知"}, nil },
		subjects: &subjectCache{entries: make(map[string]subjectEntry), capacity: 2, ttl: time.Minute, lookup: func(context.Context, string) (string, error) { return "subject", nil }}}
	go d.run(ctx)
	hub := &Hub{Push: d}
	hub.setReady(true)
	stream, unsubscribe, ok := hub.subscribe("internal-user")
	defer unsubscribe()
	if !ok {
		t.Fatal("hub not ready")
	}
	e := event("question.updated", "session", `{"decision_status":"pending","decision_id":"card","revision":1}`)
	hub.deliver(e)
	select {
	case <-sender.started:
	case <-time.After(time.Second):
		t.Fatal("push did not start")
	}
	done := make(chan struct{})
	go func() {
		for range 40 {
			hub.deliver(e)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked realtime delivery")
	}
	for range 41 {
		select {
		case <-stream:
		case <-time.After(time.Second):
			t.Fatal("SSE event lost")
		}
	}
	srv := Service{Hub: hub}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 {
		t.Fatal("push failure affects health")
	}
}

func noticeTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := fmt.Sprintf("push_dispatch_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP SCHEMA " + schema + " CASCADE") })
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	migration, err := os.ReadFile("../migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Share Core's migration lock: concurrent schemas install one pg_trgm per database.
	if _, err = db.Exec("SELECT pg_advisory_xact_lock(4075139);"+string(migration)); err != nil {
		t.Fatal(err)
	}
	return db
}

// Simulate the database clock rather than sleeping through a fallback.
func TestNoticeGroupingAndTwoMinuteFallback(t *testing.T) {
	t.Setenv("PAICO_DEFAULT_LOCALE", "zh-CN")
	db := noticeTestDB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sql string, want int) {
		t.Helper()
		var count int
		if err := db.QueryRow("SELECT count(*) FROM " + sql).Scan(&count); err != nil || count != want {
			t.Fatal(sql, count, want, err)
		}
	}
	exec("INSERT INTO users(id,subject) VALUES('user','owner')")
	exec("INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) SELECT id,'host',subject,'Host','server' FROM users")
	exec("INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename,host_node_id) VALUES('user','bot','小派','asset','file','host')")
	exec("INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES('one','user','bot','A'),('two','user','bot','B')")
	exec("INSERT INTO items(user_id,id,title) VALUES('user','task','private')")
	exec(`INSERT INTO session_messages(id,session_id,role,content,turn_id,interrupted) VALUES
 ('welcome','one','assistant','welcome',NULL,false),('anchor','one','assistant','', 't',false),
 ('fragment','one','assistant','partial','cut',true),('u','one','user','request','t',false)`)
	exec("INSERT INTO session_messages(id,session_id,role,content,turn_id) VALUES('quiet','one','assistant','重要完工 需要确认','quiet')")
	check("session_messages WHERE id='quiet' AND status='sent'", 1)
	check("notification_intents", 0)
	card := func(id string) {
		exec(`WITH d AS (INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,turn_id,kind,target_kind,target_id,target_digest,payload_json)
 VALUES('user',$1,'task',1,'one','t','agent-approval','task','task','opaque','{}') RETURNING id,session_id,turn_id) INSERT INTO session_messages(id,session_id,turn_id,role,content) SELECT id,session_id,turn_id,'assistant','question' FROM d`, id)
	}
	candidate := func(id string) pushCandidate {
		return pushCandidate{user: "user", decision: id, resourceID: "one", revision: 1}
	}
	exec("INSERT INTO session_messages(important,id,session_id,role,content,turn_id) VALUES(true,'answer','one','assistant','private path /tmp/fixture','t')")
	card("first")
	card("second")
	check("notification_intents WHERE decisions ?& ARRAY['first','second'] AND message_id='answer' AND due_at<=clock_timestamp()", 1)
	exec("INSERT INTO notification_views VALUES('user','device','tab','gen',1,'two',now()+interval '30 seconds',now()+interval '30 seconds')")
	n, err := resolvePush(ctx, db, candidate("first"))
	if err != nil || n.count != 2 || n.message || n.name != "小派" || strings.Contains(n.body, "private") {
		t.Fatal("wrong priority", n, err)
	}
	check("event_outbox WHERE type='notice.ready' AND resource_id='one' AND payload->>'bot_id'='bot' AND payload->>'session_id'='one' AND payload->>'notice_id' IS NOT NULL", 1)
	exec("UPDATE decisions SET status='accepted',revision=2")
	card("next")
	check("notification_intents", 2)
	exec("UPDATE notification_views SET visible_session_id='one'")
	suppressed := func(id string) {
		t.Helper()
		if _, err := resolvePush(ctx, db, candidate(id)); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("expected suppression", err)
		}
	}
	suppressed("next")
	check("notification_intents WHERE suppressed_at IS NOT NULL AND due_at=created_at+interval '2 minutes'", 1)
	suppressed("next")
	exec("UPDATE notification_intents SET created_at=now()-interval '2 minutes',due_at=now() WHERE decisions ? 'next'")
	if n, err = resolvePush(ctx, db, candidate("next")); err != nil || n.count != 1 {
		t.Fatal("missing mobile fallback", err)
	}
	suppressed("next")
	check("event_outbox WHERE type='notice.ready'", 1)
	exec("UPDATE decisions SET status='accepted',revision=2 WHERE id='next'")
	card("cancel")
	suppressed("cancel")
	exec("UPDATE decisions SET status='revoked',revision=2,revocation_reason='revoked' WHERE id='cancel'")
	check("notification_intents WHERE decisions ? 'cancel' AND due_at IS NULL", 1)
	exec("INSERT INTO session_messages(important,id,session_id,role,content,turn_id) VALUES(true,'ordinary','two','assistant','visible','other')")
	exec("UPDATE notification_intents SET due_at=now() WHERE message_id='ordinary'")
	var notice string
	if err := db.QueryRow("SELECT notice_id FROM notification_intents WHERE message_id='ordinary'").Scan(&notice); err != nil {
		t.Fatal(err)
	}
	if n, err = resolvePush(ctx, db, pushCandidate{user: "user", id: notice, resourceID: "two"}); err != nil || !n.message || n.id != notice || n.body != "visible" {
		t.Fatal("missing chat push", err)
	}
	check("event_outbox WHERE type='notice.ready'", 2)
	check("event_outbox WHERE type='notice.closed'", 1)
	replay := recentNotices(ctx, db, "user")
	if len(replay) != 1 || !reflect.DeepEqual(replay[0].Payload, n.desktopPayload()) || len(recentNotices(ctx, db, "other")) != 0 {
		t.Fatal("invalid or cross-account replay")
	}
	again := recentNotices(ctx, db, "user")
	if len(again) != 1 || again[0].ID != replay[0].ID || again[0].ResourceID != "two" || !strings.Contains(string(again[0].Payload), notice) {
		t.Fatal("reconnect changed the notice or destination")
	}
	exec("UPDATE notification_intents SET desktop_at=now()-interval '31 seconds' WHERE message_id='ordinary'")
	if len(recentNotices(ctx, db, "user")) != 0 {
		t.Fatal("expired notice replayed")
	}
	check("event_outbox WHERE type='notice.ready'", 2)

	exec(`INSERT INTO session_messages(important,id,session_id,role,content,thinking,attachment_count,turn_id)
 VALUES(true,'photo','two','assistant','','internal',1,'album');
 INSERT INTO session_attachments(id,user_id,bot_id,session_id,message_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind)
 VALUES('pic','user','bot','two','photo','object','batch','upload','private.png','image/png',1,'image');
 UPDATE notification_intents SET due_at=now() WHERE message_id='photo'`)
	if err = db.QueryRow("SELECT notice_id FROM notification_intents WHERE message_id='photo'").Scan(&notice); err != nil {
		t.Fatal(err)
	}
	n, err = resolvePush(ctx, db, pushCandidate{user: "user", id: notice, resourceID: "two"})
	if err != nil || n.body != "[图片]" || pushRequest(pushCandidate{}, n, "fixture").TemplateVars["locale.en.body"] != "[Image]" {
		t.Fatal("attachment preview", err)
	}
}

type countedPush struct{ calls int }

func (s *countedPush) Send(_ context.Context, req pushsdk.SendRequest) (pushsdk.MessageResponse, error) {
	s.calls++
	return pushsdk.MessageResponse{}, nil
}

func TestPushBlockedPrefixLease(t *testing.T) {
	db := noticeTestDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO users(id,subject) VALUES('bad','bad'),('good','good'),('gone','gone');
 INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) SELECT id,'host',subject,'Host','server' FROM users;
 INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename,host_node_id) SELECT id,id,'Pai','asset','file','host' FROM users;
 INSERT INTO bot_sessions(id,user_id,bot_id,title) SELECT id,id,id,'chat' FROM users;
 INSERT INTO session_messages(important,id,session_id,role,content,turn_id)
 SELECT true,n::text,CASE WHEN n=0 THEN 'gone' WHEN n=129 THEN 'good' ELSE 'bad' END,'assistant','reply',n::text FROM generate_series(0,129) n;
 UPDATE notification_intents SET due_at=now()-interval '5 seconds'+message_id::integer*interval '1 ms';
 UPDATE users SET deleted_at=now() WHERE id='gone'`); err != nil {
		t.Fatal(err)
	}
	sender := &countedPush{}
	d := PushDispatcher{db: db, sender: sender, queue: make(chan pushCandidate, 256), subjects: &subjectCache{entries: map[string]subjectEntry{}, capacity: 8, ttl: time.Minute, lookup: func(_ context.Context, user string) (string, error) {
		if user == "bad" {
			return "", errors.New("unavailable")
		}
		return user, nil
	}}, resolve: func(ctx context.Context, c pushCandidate) (pushNotice, error) { return resolvePush(ctx, db, c) }}
	d.sweep(ctx)
	if len(d.queue) != 128 {
		t.Fatal(len(d.queue))
	}
	for range 128 {
		d.dispatch(ctx, <-d.queue)
	}
	d.sweep(ctx)
	if len(d.queue) != 1 {
		t.Fatal("starved or duplicate", len(d.queue))
	}
	d.dispatch(ctx, <-d.queue)
	var ok bool
	if err := db.QueryRow(`SELECT count(*) FILTER(WHERE user_id='bad' AND due_at>now() AND attempts=1)=128 AND count(*) FILTER(WHERE user_id='good' AND pushed_at IS NOT NULL)=1 AND count(*) FILTER(WHERE user_id='gone' AND due_at IS NOT NULL)=0 FROM notification_intents`).Scan(&ok); err != nil || !ok || sender.calls != 1 {
		t.Fatal("wrong eligibility or backoff", err, sender.calls)
	}
}

func TestPushDispatchPostgresMapping(t *testing.T) {
	t.Setenv("PAICO_DEFAULT_LOCALE", "en-US")
	db := noticeTestDB(t)
	user, bot, session, message := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(id,subject) VALUES($1,'identity-subject')", user)
	exec("UPDATE users SET preferred_locale='zh-CN',profile_updated_at=now() WHERE id=$1", user)
	exec("INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) SELECT id,'host',subject,'Host','server' FROM users")
	exec("INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename,host_node_id) VALUES($1,$2,'private name','asset','file','host')", user, bot)
	exec("INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$2,$3,'private title')", session, user, bot)
	exec("INSERT INTO session_messages(important,id,session_id,role,content,turn_id) VALUES(true,$1,$2,'assistant','Bearer private token',$3)", message, session, strings.Repeat("e", 32))
	// The same Pai has another chat; the reply must not inherit the active chat or a message ID.
	other := strings.Repeat("f", 32)
	exec("INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$2,$3,'other')", other, user, bot)
	exec("UPDATE notification_intents SET due_at=now() WHERE message_id=$1", message)
	var notice string
	if err := db.QueryRow("SELECT notice_id FROM notification_intents WHERE message_id=$1", message).Scan(&notice); err != nil {
		t.Fatal(err)
	}
	reply := pushCandidate{user: user, id: notice, resourceID: session}
	n, err := resolvePush(context.Background(), db, reply)
	if err != nil || !n.message || pushRequest(reply, n, "identity-subject").DeepLink != "skiff://bot/"+bot+"/session/"+session {
		t.Fatal("wrong reply deep link", err)
	}
	var destination, owner, chat string
	if err := db.QueryRow(`SELECT resource_id,payload->>'bot_id',payload->>'session_id' FROM event_outbox
		WHERE type='notice.ready' AND payload->>'notice_id'=$1`, notice).Scan(&destination, &owner, &chat); err != nil || destination != session || owner != bot || chat != session {
		t.Fatal("wrong desktop destination", err, destination, owner, chat)
	}
	got := make(chan pushsdk.SendRequest, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req pushsdk.SendRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		got <- req
		w.Write([]byte(`{}`))
	}))
	defer upstream.Close()
	client, err := pushsdk.NewClient(upstream.URL, pushsdk.WithDefaultAppID("skiff"), pushsdk.WithBearerToken("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := NewPushDispatcher(ctx, db, client)
	var e eventbus.Event
	err = db.QueryRow("SELECT event_id::text,type,user_id,resource_type,resource_id,occurred_at,payload FROM event_outbox WHERE type='message.created' AND resource_id=$1 ORDER BY event_id LIMIT 1", message).Scan(&e.ID, &e.Type, &e.UserID, &e.ResourceType, &e.ResourceID, &e.OccurredAt, &e.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := candidate(e); ok {
		t.Fatal("an outbox message must not bypass its durable intent")
	}
	exec("INSERT INTO items(user_id,id,title) VALUES($1,'task','private')", user)
	exec(`INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,kind,target_kind,target_id,target_digest,payload_json)
       VALUES($1,$2,'task',1,$3,'agent-approval','task','task','fixture','{}')`, user, message, session)
	e = event("question.updated", "session", string(mustPayload(message)))
	e.UserID, e.ResourceID = user, session
	c, ok := candidate(e)
	if !ok {
		t.Fatal("decision not classified")
	}
	d.Enqueue(e)
	d.Enqueue(e)
	select {
	case req := <-got:
		if !reflect.DeepEqual(req.UserIDs, []string{"identity-subject"}) || req.Body != "有一项决定需要你确认。" || !strings.HasPrefix(req.IdempotencyKey, "skiff:"+user+":notice:") || req.DeepLink != "skiff://bot/"+bot+"/session/"+session {
			t.Fatalf("unexpected push %+v", req)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("push missing")
	}
	if _, err := resolvePush(ctx, db, c); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("duplicate revision", err)
	}
	exec("UPDATE decisions SET status='accepted',revision=2")
	if _, err := resolvePush(ctx, db, c); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("settled decision", err)
	}
	c.decision = "expired"
	exec("INSERT INTO session_messages(id,session_id,role,content) VALUES('expired',$1,'assistant','')", session)
	exec(`INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,kind,target_kind,target_id,target_digest,payload_json,expires_at)
       VALUES($1,'expired','task',1,$2,'task-question','task','task','fixture','{}',now())`, user, session)
	if _, err := resolvePush(ctx, db, c); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("expired decision", err)
	}
}

func mustPayload(id string) []byte {
	b, _ := json.Marshal(map[string]any{"decision_status": "pending", "decision_id": id, "revision": 1})
	return b
}

func TestNotificationSummary(t *testing.T) {
	t.Setenv("PAICO_DEFAULT_LOCALE", "zh-CN")
	const fallback = "收到一条新消息。"
	long := strings.Repeat("好", 58) + "👩🏽‍💻"
	for _, tc := range []struct{ content, kind, want string }{
		{"周报已整理好。", "", "周报已整理好。"},
		{"\n## **周报**   [已完成](https://example.test) 🎉\n\n第二段", "", "周报 已完成 🎉"},
		{long + "继续", "", long + "…"},
		{"  ", "image", "[图片]"}, {"", "file", "[文件]"}, {"  ", "", fallback},
		{"验证码 123456", "", fallback}, {"Bearer synthetic", "", fallback}, {"**API_Key**: synthetic", "", fallback},
		{"<think>hidden</think>", "", fallback}, {"```json\n{}\n```", "", fallback}, {"查看 /tmp/fixture", "", fallback},
	} {
		n := pushNotice{kind: tc.kind}
		n.prepare("小派", tc.content, "")
		req := pushRequest(pushCandidate{}, n, "fixture")
		if req.Title != "小派" || req.Body != tc.want || req.TemplateVars["locale.zh.body"] != tc.want || !strings.Contains(string(n.desktopPayload()), tc.want) {
			t.Errorf("got %q want %q", req.Body, tc.want)
		}
	}
}
