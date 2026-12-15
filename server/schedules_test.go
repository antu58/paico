package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestScheduleCron(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	must(err)
	start := time.Date(2026, 12, 31, 23, 59, 0, 0, shanghai)
	for _, tc := range []struct {
		expr string
		want time.Time
	}{
		{"0 8,20 * * *", time.Date(2027, 1, 1, 8, 0, 0, 0, shanghai)},
		{"0 8 * * 7", time.Date(2027, 1, 3, 8, 0, 0, 0, shanghai)},
		{"0 8 * * 0", time.Date(2027, 1, 3, 8, 0, 0, 0, shanghai)},
		{"*/30 1-3 * * *", time.Date(2027, 1, 1, 1, 0, 0, 0, shanghai)},
		{"0 0 29 2 *", time.Date(2028, 2, 29, 0, 0, 0, 0, shanghai)},
		{"0 0 1 * 0", time.Date(2027, 1, 1, 0, 0, 0, 0, shanghai)},
	} {
		c, err := parseScheduleCron(tc.expr)
		must(err)
		next, err := c.next(start, shanghai)
		must(err)
		if !next.Equal(tc.want) {
			t.Errorf("%s: got %s want %s", tc.expr, next, tc.want)
		}
	}
	for _, expr := range []string{"* * * *", "60 0 * * *", "*/0 * * * *", "0 25 * * *", "0 0 * * 8", "0 0 * 13 *", "0 0 0 * *", "0 2-1 * * *", "0 0 * * 1,", "@daily"} {
		if _, err := parseScheduleCron(expr); err == nil {
			t.Errorf("accepted invalid cron %q", expr)
		}
	}
	ny, err := time.LoadLocation("America/New_York")
	must(err)
	c, err := parseScheduleCron("30 1 * * *")
	must(err)
	first, err := c.next(time.Date(2026, 11, 1, 0, 0, 0, 0, ny), ny)
	must(err)
	second, err := c.next(first, ny)
	must(err)
	if second.Sub(first) != time.Hour {
		t.Fatalf("fall-back duplicate missed: %s %s", first, second)
	}
}

// All database and filesystem writes stay in a new schema and t.TempDir.
func TestSchedulesPostgres(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL schedule integration")
	}
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "schedules_test_" + id()
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	must(err)
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	defer db.Close()
	must(migrate(db))
	must(migrate(db))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	for k, v := range map[string]string{"SKIFF_MAX_ACTIVE_SCHEDULES": "20", "SKIFF_MIN_SCHEDULE_INTERVAL_HOURS": "12", "SKIFF_SCHEDULE_GLOBAL_CONCURRENCY": "4", "SKIFF_SCHEDULE_USER_CONCURRENCY": "2", "SKIFF_SCHEDULE_JITTER_SECONDS": "0"} {
		t.Setenv(k, v)
	}
	a := &app{db: db, root: t.TempDir(), issuer: "https://identity.test", gatewayIP: "127.0.0.1", calls: map[string]callContext{}}

	configureTestCLI(a)
	seedUser := func(subject string) actor {
		p := actor{UserID: id(), Subject: subject, Expires: time.Now().Add(time.Hour)}
		exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", p.UserID, p.Subject)
		exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud',$2,'Cloud','cloud')`, p.UserID, p.Subject)
		return p
	}
	p, other := seedUser("schedule-owner"), seedUser("schedule-other")
	seedBot := func(p actor, name string) string {
		key := id()
		exec(ctx, db, `INSERT INTO bots(user_id,id,name,kind,avatar_file_id,avatar_filename) VALUES($1,$2,$3,'project','file','avatar.webp')`, p.UserID, key, name)
		a.ensureBotFiles(p.UserID, key, name, "", "")
		return key
	}
	// The real protected secretary cannot be deleted; use a normal creator
	// for the deletion lifecycle while keeping the same cross-member roles.
	creator, executor, otherBot := seedBot(p, "小秘书"), seedBot(p, "项目经理"), seedBot(other, "其他成员")
	project := id()
	exec(ctx, db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Project')`, p.UserID, project)
	exec(ctx, db, `INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)`, p.UserID, project, creator)
	token, external, otherToken := id()+id(), id()+id(), id()+id()
	a.calls[token] = callContext{Actor: p, Bot: creator, Permission: "plain_chat", Until: p.Expires}
	a.calls[external] = callContext{Actor: p, Bot: creator, Permission: "read_only", Project: project, Until: p.Expires}
	a.calls[otherToken] = callContext{Actor: other, Bot: otherBot, Permission: "plain_chat", Until: other.Expires}
	h := a.handler()
	headers := func(r *http.Request, p actor, op string) {
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": p.Subject, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": p.Expires.Format(time.RFC3339Nano)} {
			r.Header.Set(k, v)
		}
	}
	call := func(method, path, op string, p actor, cap string, data any, status int) []byte {
		t.Helper()
		body, err := json.Marshal(data)
		must(err)
		r := httptest.NewRequest(method, path, strings.NewReader(string(body)))
		r.RemoteAddr = "127.0.0.1:1234"
		headers(r, p, op)
		r.Header.Set("Content-Type", "application/json")
		if cap != "" {
			r.Header.Set("Authorization", "Bearer "+cap)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: want %d got %d: %s", method, path, status, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	tool := func(cap, name string, data any, status int) []byte {
		t.Helper()
		// Each owner request has its own source session. Release the lease
		// after the callback so same-Pai schedules can run in that session.
		if c := a.calls[cap]; c.Permission == "plain_chat" {
			c = testOwnerToolTurn(ctx, a, c.Actor, c.Bot)
			a.calls[cap] = c
			defer exec(ctx, db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1 AND active_turn_id=$2", c.Session, c.Turn)
		}
		return call("POST", "/internal/tools/"+name, "", p, cap, data, status)
	}
	create := func(cap string, data map[string]any) scheduledTask {
		t.Helper()
		var s scheduledTask
		must(json.Unmarshal(tool(cap, "create_schedule", data, 201), &s))
		return s
	}
	interval := func(content string) map[string]any {
		return map[string]any{"schedule_kind": "interval", "interval_seconds": 43200, "content": content}
	}
	patch := func(key string, data any, status int) []byte {
		return call("PATCH", "/api/v1/schedules/"+key, "updateSchedule", p, "", data, status)
	}
	run := func(p actor, key string, status int) {
		call("POST", "/api/v1/schedules/"+key+"/run", "runSchedule", p, "", nil, status)
	}
	checkCode := func(data []byte, code string) {
		t.Helper()
		var e map[string]string
		must(json.Unmarshal(data, &e))
		if e["code"] != code {
			t.Fatalf("expected %s: %s", code, data)
		}
	}
	get := func(p actor, key string) scheduledTask { return scheduleFor(ctx, db, p.UserID, key) }
	wait := func(f func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for !f() {
			if time.Now().After(deadline) {
				t.Fatal("scheduler transition timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	d := a.scheduler()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }
	started := make(chan scheduledTask, 16)
	release := make(chan struct{})
	var failTurns atomic.Bool
	d.execute = func(ctx context.Context, s scheduledTask, actor actor, session, turn, msg, name, persona string, target cloudChatTarget, externalID string) (chatModelReply, error) {
		if s.Content == "hold" {
			started <- s
			select {
			case <-release:
			case <-ctx.Done():
				return chatModelReply{}, ctx.Err()
			}
		}
		if s.Content == "auth required" {
			return chatModelReply{}, cliAuthRequired
		}
		if s.Content == "fail" && failTurns.Load() {
			return chatModelReply{}, errors.New("fixture model unavailable")
		}
		if !taskCodePattern.MatchString(s.taskCode) || !exists(ctx, db, `SELECT FROM items i JOIN session_messages m ON m.id=$6
   WHERE i.user_id=$1 AND i.bot_id=$2 AND i.session_id=$3 AND i.source_turn_id=$4 AND i.code=$5 AND i.status='doing'
   AND m.queue_input->'source'->>'task_id'=i.id AND m.queue_input->'source'->>'schedule_id'=$7`, s.UserID, s.ExecutorBotID, session, turn, s.taskCode, msg, s.ID) {
			t.Error("schedule did not bind the executor task")
		}
		call := callContext{Actor: actor, Permission: "plain_chat", Bot: s.ExecutorBotID, Session: session, Turn: turn, SourceMessageID: msg, Scheduled: true}
		tx(ctx, db, func(t *sql.Tx) { admitWorkspaceOrigin(ctx, t, &call) })
		if !taskWriteAllowed(call) || call.TaskID == "" {
			t.Error("untrusted schedule")
			return chatModelReply{}, errors.New("no task")
		}
		a.updateTaskTool(ctx, call, input{"task_code": mustJSON(s.taskCode), "status": mustJSON("done")})
		return chatModelReply{Text: "执行成功：" + s.Content}, nil
	}
	checkCode(tool(token, "create_schedule", map[string]any{"schedule_kind": "interval", "interval_seconds": 43199, "content": "short"}, 400), "SCHEDULE_INTERVAL_TOO_SHORT")
	checkCode(tool(token, "create_schedule", map[string]any{"schedule_kind": "cron", "cron_expr": "0 */6 * * *", "content": "short"}, 400), "SCHEDULE_INTERVAL_TOO_SHORT")
	// The next 64 daily occurrences do not reach spring DST; validate a
	// whole year as well to catch a nominally 12h expression's 11h gap.
	checkCode(tool(token, "create_schedule", map[string]any{"schedule_kind": "cron", "cron_expr": "0 0,12 * * *", "timezone": "America/New_York", "content": "DST"}, 400), "SCHEDULE_INTERVAL_TOO_SHORT")
	cron := create(token, map[string]any{"schedule_kind": "cron", "cron_expr": "0 0,12 * * *", "content": "cron", "executor_bot_name": "项目经理"})
	if cron.ExecutorBotID != executor || cron.CreatorBotID == nil || *cron.CreatorBotID != creator || cron.CreatorBotName != "小秘书" || cron.ExecutorBotName != "项目经理" {
		t.Fatalf("wrong cross-member identities: %+v", cron)
	}
	checkCode(tool(token, "create_schedule", map[string]any{"schedule_kind": "once", "run_at": now.Add(-time.Second), "content": "past"}, 400), "SCHEDULE_TIME_IN_PAST")
	once := create(token, map[string]any{"schedule_kind": "once", "run_at": now.Add(2 * time.Minute), "content": "one"})
	if once.NextRunAt == nil || !once.NextRunAt.Equal(now.Add(2*time.Minute)) {
		t.Fatal("one-off jittered or rejected")
	}
	invalid := interval("invalid")
	invalid["executor_bot_id"] = otherBot
	tool(token, "create_schedule", invalid, 403)
	for _, name := range []string{"create_schedule", "update_schedule", "delete_schedule"} {
		tool(external, name, map[string]any{"schedule_id": cron.ID}, 403)
	}
	if result := tool(external, "list_schedules", map[string]any{}, 200); !strings.Contains(string(result), `"schedules":[]`) {
		t.Fatal("external connector exposed private schedules")
	}
	tool(otherToken, "update_schedule", map[string]any{"schedule_id": cron.ID, "content": "steal"}, 404)
	tool(token, "update_schedule", map[string]any{"schedule_id": cron.ID, "content": "跨成员任务"}, 200)
	checkCode(patch(cron.ID, map[string]any{"cron_expr": "0 * * * *"}, 400), "SCHEDULE_INTERVAL_TOO_SHORT")
	patch(cron.ID, map[string]any{"cron_expr": "0 8,20 * * *"}, 200)
	if get(p, cron.ID).Content != "跨成员任务" {
		t.Fatal("tool edit not persisted")
	}
	var filler []scheduledTask
	for range 18 {
		filler = append(filler, create(token, interval("filler")))
	}
	checkCode(tool(token, "create_schedule", interval("21st"), 409), "SCHEDULE_LIMIT_REACHED")
	patch(filler[0].ID, map[string]any{"enabled": false}, 200)
	newTask := create(token, interval("replacement"))
	checkCode(patch(filler[0].ID, map[string]any{"enabled": true}, 409), "SCHEDULE_LIMIT_REACHED")

	schedulerCtx, stopScheduler := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); d.run(schedulerCtx) }()
	defer func() { stopScheduler(); <-done }()
	// Force the natural due scan without sleeping two minutes or manually
	// running the one-shot. It must release a quota slot on completion.
	exec(ctx, db, `UPDATE scheduled_tasks SET next_run_at=$3 WHERE user_id=$1 AND id=$2`, p.UserID, once.ID, now)
	d.signal()
	wait(func() bool { return get(p, once.ID).Status == "completed" })
	completed := get(p, once.ID)
	if completed.Enabled || completed.NextRunAt != nil || completed.LastRunStatus != "succeeded" {
		t.Fatalf("one-off not completed: %+v", completed)
	}
	login := create(token, map[string]any{"schedule_kind": "once", "run_at": now.Add(time.Minute), "content": "auth required"})
	run(p, login.ID, 202)
	wait(func() bool { return get(p, login.ID).LastRunStatus == "failed" })
	if s := get(p, login.ID); s.Enabled || s.NextRunAt != nil || s.LastError != cliAuthRequired.reason() || s.ConsecutiveFailures != 1 {
		t.Fatal("one-off Agy login failure should require a manual retry")
	}
	tool(token, "delete_schedule", map[string]any{"schedule_id": login.ID}, 200)
	extra := create(token, interval("slot released"))
	tool(token, "delete_schedule", map[string]any{"schedule_id": extra.ID}, 200)
	tool(token, "delete_schedule", map[string]any{"schedule_id": newTask.ID}, 200)
	for _, s := range filler {
		tool(token, "delete_schedule", map[string]any{"schedule_id": s.ID}, 200)
	}
	var list struct {
		Schedules []scheduledTask `json:"schedules"`
		Limits    scheduleLimits  `json:"limits"`
	}
	must(json.Unmarshal(call("GET", "/api/v1/schedules", "listSchedules", p, "", nil, 200), &list))
	if len(list.Schedules) != 2 || list.Limits != (scheduleLimits{20, 12}) {
		t.Fatalf("bad list %+v", list)
	}
	must(json.Unmarshal(tool(token, "list_schedules", map[string]any{"executor_bot_id": executor}, 200), &list))
	if len(list.Schedules) != 1 || list.Schedules[0].ID != cron.ID {
		t.Fatal("tool filter mismatch")
	}
	must(json.Unmarshal(tool(token, "list_schedules", map[string]any{"include_completed": true}, 200), &list))
	if len(list.Schedules) != 2 {
		t.Fatal("completed not included")
	}
	workspace := call("GET", "/api/v1/workspace", "workspaceSnapshot", p, "", nil, 200)
	var snap struct {
		Schedules []scheduledTask `json:"schedules"`
		Limits    scheduleLimits  `json:"schedule_limits"`
	}
	must(json.Unmarshal(workspace, &snap))
	if len(snap.Schedules) != 2 || snap.Limits != (scheduleLimits{20, 12}) {
		t.Fatal("workspace schedule contract missing")
	}
	run(p, cron.ID, 202)
	wait(func() bool { return get(p, cron.ID).LastRunStatus == "succeeded" })
	initialSession := get(p, cron.ID).SessionID
	if initialSession == nil {
		t.Fatal("no dedicated conversation")
	}
	run(p, cron.ID, 202)
	wait(func() bool {
		return get(p, cron.ID).RunningAt == nil && !exists(ctx, db, `SELECT 1 FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, p.UserID, cron.ID)
	})
	if s := get(p, cron.ID); s.SessionID == nil || *s.SessionID != *initialSession {
		t.Fatal("session not reused")
	}
	if !exists(ctx, db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND bot_id=$2 AND status='idle' AND has_unread AND unread_count=2`, *initialSession, executor) {
		t.Fatal("completion not marked unread")
	}
	if !exists(ctx, db, `SELECT 1 FROM session_messages WHERE session_id=$1 GROUP BY session_id HAVING count(*)=4`, *initialSession) {
		t.Fatal("messages missing")
	}
	call("DELETE", "/api/v1/sessions/"+*initialSession, "deleteChatSession", p, "", nil, 204)
	run(p, cron.ID, 202)
	wait(func() bool {
		s := get(p, cron.ID)
		return s.LastRunStatus == "succeeded" && s.SessionID != nil && *s.SessionID != *initialSession
	})

	// Both global and per-account slots are independently enforced while
	// another account has queued work. No goroutine is started for waiters.
	var holds []struct {
		p actor
		s scheduledTask
	}
	for _, pair := range []struct {
		p     actor
		cap   string
		count int
	}{{p, token, 4}, {other, otherToken, 3}} {
		for range pair.count {
			holds = append(holds, struct {
				p actor
				s scheduledTask
			}{pair.p, create(pair.cap, interval("hold"))})
		}
	}
	for _, hold := range holds {
		run(hold.p, hold.s.ID, 202)
	}
	active := map[string]int{}
	var overlapping scheduledTask
	for range 4 {
		select {
		case s := <-started:
			active[s.UserID]++
			if s.UserID == p.UserID {
				overlapping = s
			}
		case <-time.After(8 * time.Second):
			t.Fatal("missing background slots")
		}
	}
	if active[p.UserID] != 2 || active[other.UserID] != 2 {
		t.Fatalf("wrong per-account slots: %v", active)
	}
	select {
	case s := <-started:
		t.Fatalf("global concurrency exceeded: %+v", s)
	case <-time.After(100 * time.Millisecond):
	}
	current := get(p, overlapping.ID)
	if current.RunningAt == nil || current.SessionID == nil || !exists(ctx, db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND status='running'`, *current.SessionID) {
		t.Fatal("running session missing")
	}
	run(p, overlapping.ID, 409)
	exec(ctx, db, `UPDATE scheduled_tasks SET next_run_at=$3 WHERE user_id=$1 AND id=$2`, p.UserID, overlapping.ID, now.Add(-time.Second))
	d.signal()
	wait(func() bool { return get(p, overlapping.ID).LastRunStatus == "skipped_overlap" })
	if s := get(p, overlapping.ID); s.ConsecutiveFailures != 0 || s.NextRunAt == nil || !s.NextRunAt.After(now) {
		t.Fatal("overlap did not advance")
	}
	close(release)
	for _, hold := range holds {
		wait(func() bool { return get(hold.p, hold.s.ID).LastRunStatus == "succeeded" })
	}

	// Real SSE service receives the committed event; avoid mixing fixture
	// creation traffic into the bounded subscription.
	exec(ctx, db, "DELETE FROM event_outbox")
	bus := &eventbus.Memory{}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	wait(hub.Ready)
	sse := httptest.NewServer(notification.Service{Hub: hub, Authenticate: notification.GatewayAuth(db, a.gatewayIP, a.issuer)}.Handler())
	defer sse.Close()
	streamCtx, stopStream := context.WithCancel(ctx)
	defer stopStream()
	req, err := http.NewRequestWithContext(streamCtx, "GET", sse.URL+"/notifications/stream", nil)
	must(err)
	headers(req, p, "streamWorkspaceEvents")
	resp, err := sse.Client().Do(req)
	must(err)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("SSE returned %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	if !scanner.Scan() || scanner.Text() != "event: ready" {
		t.Fatal("missing SSE ready")
	}
	events := make(chan eventbus.Event, 128)
	go func() {
		defer close(events)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "data: ") {
				var e eventbus.Event
				if json.Unmarshal([]byte(strings.TrimPrefix(scanner.Text(), "data: ")), &e) == nil && e.Type != "" {
					select {
					case events <- e:
					case <-streamCtx.Done():
						return
					}
				}
			}
		}
	}()
	go eventbus.RunOutbox(streamCtx, db, bus)
	waitEvent := func(kind, key string) eventbus.Event {
		t.Helper()
		deadline := time.After(8 * time.Second)
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("SSE disconnected")
				}
				if e.UserID != p.UserID {
					t.Fatal("SSE leaked another account")
				}
				if e.Type == kind && (key == "" || e.ResourceID == key) {
					return e
				}
			case <-deadline:
				t.Fatalf("missing SSE %s %s", kind, key)
			}
		}
	}
	failure := create(token, interval("fail"))
	if e := waitEvent("schedule.updated", failure.ID); e.ResourceType != "schedule" {
		t.Fatal("wrong SSE resource type")
	}
	failTurns.Store(true)
	for n := 1; n <= 3; n++ {
		run(p, failure.ID, 202)
		wait(func() bool { return get(p, failure.ID).ConsecutiveFailures == n })
	}
	failed := get(p, failure.ID)
	if failed.Status != "paused" || failed.Enabled || failed.NextRunAt != nil || failed.LastRunStatus != "failed" {
		t.Fatalf("circuit not opened: %+v", failed)
	}
	e := waitEvent("notification.created", "")
	var notice testNotification
	must(json.Unmarshal(e.Payload, &notice))
	if notice.Kind != "schedule.failed" || notice.ResourceID != failure.ID || notice.Status != "pending" || notice.RetryAction != "schedule.run" || notice.TitleEN == "" || notice.MessageEN == "" {
		t.Fatalf("bad circuit notification %+v", notice)
	}
	failTurns.Store(false)
	call("POST", "/api/v1/notifications/"+notice.ID+"/retry", "retryNotification", p, "", nil, 202)
	wait(func() bool {
		s := get(p, failure.ID)
		return s.LastRunStatus == "succeeded" && s.Status == "active" && s.Enabled && s.ConsecutiveFailures == 0 && s.NextRunAt != nil
	})
	e = waitEvent("notification.updated", notice.ID)
	must(json.Unmarshal(e.Payload, &notice))
	if notice.Status != "resolved" {
		t.Fatal("retry did not resolve notification")
	}
	waitEvent("toast", failure.ID)

	// Repeated errors produce a fresh pending notification after recovery;
	// deleting the task or executing member resolves it, never a dead dot.
	failTurns.Store(true)
	for n := 1; n <= 3; n++ {
		run(p, failure.ID, 202)
		wait(func() bool { return get(p, failure.ID).ConsecutiveFailures == n })
	}
	call("DELETE", "/api/v1/schedules/"+failure.ID, "deleteSchedule", p, "", nil, 204)
	if exists(ctx, db, `SELECT 1 FROM user_notifications WHERE user_id=$1 AND resource_id=$2 AND status='pending'`, p.UserID, failure.ID) {
		t.Fatal("deletion left pending notification")
	}
	// A failed run remains actionable even after its rule is deleted.
	call("DELETE", "/api/v1/bots/"+creator, "delete_bots", p, "", nil, 409)
	var pending []struct{ ID, Status string }
	must(json.Unmarshal(many(ctx, db, "SELECT id,status FROM items WHERE user_id=$1 AND status IN "+taskActive, p.UserID), &pending))
	if len(pending) < 6 {
		t.Fatal("missing failed scheduled tasks", pending)
	}
	for _, task := range pending {
		if task.Status != "needs-you" {
			t.Fatal("stranded scheduled task", task)
		}
		call("POST", "/api/v1/tasks/"+task.ID+"/cancel", "cancelTask", p, "", map[string]any{}, 200)
	}
	exec(ctx, db, `UPDATE bots SET name='小秘书新名' WHERE user_id=$1 AND id=$2`, p.UserID, creator)
	exec(ctx, db, `UPDATE bots SET name='经理新名' WHERE user_id=$1 AND id=$2`, p.UserID, executor)
	call("DELETE", "/api/v1/bots/"+creator, "delete_bots", p, "", nil, 204)
	kept := get(p, cron.ID)
	if kept.CreatorBotID != nil || kept.CreatorBotName != "小秘书新名" || kept.ExecutorBotName != "经理新名" {
		t.Fatalf("creator snapshot lost: %+v", kept)
	}
	tx(ctx, db, func(t *sql.Tx) {
		notificationLock(ctx, t, p.UserID)
		scheduleFailureOperation(kept).recordFailure(ctx, t, p.UserID, asyncFailure{"SCHEDULE_RUN_FAILED", "fixture", "fixture"})
	})
	call("DELETE", "/api/v1/bots/"+executor, "delete_bots", p, "", nil, 204)
	if exists(ctx, db, `SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2`, p.UserID, cron.ID) || exists(ctx, db, `SELECT 1 FROM user_notifications WHERE user_id=$1 AND resource_id=$2 AND status='pending'`, p.UserID, cron.ID) {
		t.Fatal("executor deletion left orphan task or notification")
	}

	// Simulate a process crash's claim marker; startup releases it.
	recovery := create(otherToken, interval("recover"))
	exec(ctx, db, `UPDATE scheduled_tasks SET running_at=now(),last_run_status='running' WHERE user_id=$1 AND id=$2`, other.UserID, recovery.ID)
	a.recoverRunningSchedules(ctx)
	if s := get(other, recovery.ID); s.RunningAt != nil || s.LastRunStatus != "failed" {
		t.Fatal("restart did not clear claim")
	}
}
