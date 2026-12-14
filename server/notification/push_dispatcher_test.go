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
		{"message.created", "message", `{"operation":"insert","role":"assistant"}`, true},
		{"message.created", "message", `{"operation":"insert","role":"user"}`, false},
		{"message.created", "message", `{"operation":"update","role":"assistant"}`, false},
		{"question.updated", "session", `{"needs_you":true}`, true},
		{"question.updated", "session", `{"needs_you":false}`, false},
		{"question.updated", "item", `{"operation":"update"}`, true},
		{"worker.updated", "worker", `{"operation":"update"}`, true},
		{"worker.updated", "worker", `{"operation":"delete"}`, false},
		{"collaboration.updated", "collaboration", `{"operation":"update"}`, true},
		{"task.updated", "task", `{"operation":"update"}`, false},
		{"project.updated", "project", `{"operation":"update","task_projection":true}`, false},
		{"notification.created", "notification", `{"status":"pending"}`, true},
		{"notification.updated", "notification", `{"status":"pending"}`, false},
		{"toast", "schedule", `{"kind":"schedule.failed"}`, true},
		{"toast", "bot", `{"kind":"bot.delete"}`, false},
		{"connector.updated", "connector", `{"status":"error"}`, true},
		{"connector.updated", "connector", `{"status":"connected"}`, false},
		{"chat.stream.start", "session", `{}`, false},
		{"chat.stream.delta", "session", `{}`, false},
		{"chat.stream.end", "session", `{}`, false},
		{"presence.browser.heartbeat", "node", `{}`, false},
		{"memory.save.status", "session", `{"status":"saving","changed":false}`, false},
		{"memory.save.status", "session", `{"status":"saved","changed":true,"count":2,"summary":"private preference"}`, false},
		{"memory.save.status", "session", `{"status":"idle","changed":false}`, false},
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

func TestPushRequestPrivacyAndContract(t *testing.T) {
	c, ok := candidate(event("notification.created", "notification", `{"status":"pending","title":"Bearer fake-secret","message":"super private text","retry_payload":{"password":"secret"}}`))
	if !ok {
		t.Fatal("expected candidate")
	}
	bot, session := strings.Repeat("a", 32), strings.Repeat("b", 32)
	req := pushRequest(c, pushNotice{body: strings.Repeat("测", 150), bot: bot, session: session}, "identity-subject")
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "internal-user") || len([]rune(req.Body)) != 100 {
		t.Fatal("unexpected sensitive or long content")
	}
	if req.Title != "派派协作" || req.DeepLink != "skiff://bot/"+bot+"/session/"+session || req.CollapseKey != "session:"+session || req.IdempotencyKey != "skiff:notification.created:123" || req.TTLSeconds != 3600 || !reflect.DeepEqual(req.UserIDs, []string{"identity-subject"}) || !reflect.DeepEqual(req.SuppressIfActivePlatforms, []string{"desktop", "web"}) {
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
	e := event("connector.updated", "connector", `{"status":"error"}`)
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

func TestPushDispatchPostgresMapping(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("push_dispatch_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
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
	defer db.Close()
	migration, err := os.ReadFile("../migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	user, bot, session, message := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(id,subject) VALUES($1,'identity-subject')", user)
	exec("INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'private name','asset','file')", user, bot)
	exec("INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$2,$3,'private title')", session, user, bot)
	exec("INSERT INTO session_messages(id,session_id,role,content,turn_id) VALUES($1,$2,'assistant','Bearer private token',$3)", message, session, strings.Repeat("e", 32))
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
	d.Enqueue(e)
	select {
	case req := <-got:
		if !reflect.DeepEqual(req.UserIDs, []string{"identity-subject"}) || req.Body != "收到一条新回复。" || req.DeepLink != "skiff://bot/"+bot+"/session/"+session {
			t.Fatalf("unexpected push: %+v", req)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("push missing")
	}
	// Verify the actual schema's state-sensitive selectors rather than
	// relying on synthetic event type strings alone.
	resolve := func(kind, resource, key, payload, body string) pushNotice {
		t.Helper()
		v := event(kind, resource, payload)
		v.UserID = user
		v.ResourceID = key
		c, ok := candidate(v)
		if !ok {
			t.Fatal("fixture not classified")
		}
		notice, err := resolvePush(ctx, db, c)
		if body == "" {
			if !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("expected ignored state for %s, got %+v / %v", kind, notice, err)
			}
		} else if err != nil || notice.body != body {
			t.Fatalf("wrong mapping for %s: %+v / %v", kind, notice, err)
		}
		return notice
	}
	worker := strings.Repeat("f", 32)
	exec("INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'fixture-node','identity-subject','private device','desktop')", user)
	exec("INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status,session_id) VALUES($1,$2,$3,'identity-subject','fixture-node','claude','private task','queued',$4)", user, worker, bot, session)
	payload := `{"operation":"update"}`
	resolve("worker.updated", "worker", worker, payload, "")
	exec("UPDATE workers SET status='waiting_user',pending_question='{}',pending_question_id=$3 WHERE user_id=$1 AND id=$2", user, worker, strings.Repeat("a", 32))
	waiting := resolve("worker.updated", "worker", worker, payload, "设备任务需要你确认。")
	if waiting.dedup == "" || waiting.session != session {
		t.Fatal("worker waiting key or session absent")
	}
	exec("UPDATE workers SET status='succeeded',pending_question=NULL,pending_question_id=NULL WHERE user_id=$1 AND id=$2", user, worker)
	completed := resolve("worker.updated", "worker", worker, payload, "设备任务已完成。")
	if completed.dedup == waiting.dedup || completed.dedup != resolve("worker.updated", "worker", worker, payload, "设备任务已完成。").dedup {
		t.Fatal("worker state dedup incorrect")
	}
	targetBot, targetSession, order := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	exec("INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Receiver','asset','file')", user, targetBot)
	exec("INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$2,$3,'Receiver')", targetSession, user, targetBot)
	exec(`INSERT INTO bot_collaborations(id,user_id,kind,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,root_id,depth,status,title,request_body,expect_reply)
		VALUES($1,$2,'delegate',$3,$4,$5,$6,$7,$1,1,'queued','Private title','Private body',false)`, order, user, bot, session, message, targetBot, targetSession)
	for _, phase := range []struct{ status, body string }{
		{"waiting_user", "协作任务需要你确认。"}, {"completed", "协作任务已完成。"}, {"failed", "协作任务执行失败。"},
	} {
		exec("UPDATE bot_collaborations SET status=$2,expect_reply=false WHERE id=$1", order, phase.status)
		notice := resolve("collaboration.updated", "collaboration", order, payload, phase.body)
		if notice.bot != targetBot || notice.session != targetSession {
			t.Fatalf("one-way collaboration did not notify its recipient: %+v", notice)
		}
		exec("UPDATE bot_collaborations SET expect_reply=true WHERE id=$1", order)
		notice = resolve("collaboration.updated", "collaboration", order, payload, phase.body)
		if notice.bot != bot || notice.session != session {
			t.Fatalf("expected receipt did not notify its origin: %+v", notice)
		}
	}
	item := strings.Repeat("b", 32)
	exec("INSERT INTO items(user_id,id,title,status,question_card) VALUES($1,$2,'private item','needs-you','{}')", user, item)
	resolve("question.updated", "item", item, payload, "有一项待办需要你确认。")
	exec("UPDATE items SET status='done' WHERE user_id=$1 AND id=$2", user, item)
	resolve("question.updated", "item", item, payload, "")
	note := strings.Repeat("c", 32)
	exec("INSERT INTO user_notifications(user_id,id,kind,title,message) VALUES($1,$2,'schedule.failed','private title','private error')", user, note)
	resolve("notification.created", "notification", note, `{"status":"pending"}`, "定时任务执行失败。")
	exec("UPDATE user_notifications SET status='resolved' WHERE user_id=$1 AND id=$2", user, note)
	resolve("notification.created", "notification", note, `{"status":"pending"}`, "")
	exec("UPDATE users SET subject='new-subject' WHERE id=$1", user)
	s, err := d.subjects.subject(ctx, user)
	if err != nil || s != "identity-subject" {
		t.Fatal("subject cache not reused")
	}
	e.UserID = "another-user"
	d.Enqueue(e)
	select {
	case <-got:
		t.Fatal("cross-user push")
	case <-time.After(200 * time.Millisecond):
	}
}
