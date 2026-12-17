package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestAsyncNotificationRequestAndErrors(t *testing.T) {
	for _, tc := range []struct {
		query, prefer string
		async         bool
	}{
		{"", "", false},
		{"?async=0", "", false},
		{"?async=1", "", true},
		{"", "respond-async", true},
		{"", "return=minimal, Respond-Async; wait=1", true},
		{"", "not-respond-async", false},
	} {
		r := httptest.NewRequest("DELETE", "/"+tc.query, nil)
		r.Header.Set("Prefer", tc.prefer)
		if asyncRequested(r) != tc.async {
			t.Errorf("query %s prefer %s: wanted async=%v", tc.query, tc.prefer, tc.async)
		}
	}
	for _, tc := range []struct {
		reason any
		code   string
	}{
		{apiError{409, activeWorkersError}, "ACTIVE_WORKERS_EXIST"},
		{apiError{503, "ATTACHMENT_CLEANUP_FAILED: 附件删除失败，请重试"}, "ATTACHMENT_CLEANUP_FAILED"},
		{apiError{500, "STORAGE_CLEANUP_FAILED: 本地文件清理失败，请重试"}, "STORAGE_CLEANUP_FAILED"},
		{os.ErrPermission, "INTERNAL_ERROR"},
	} {
		failure := operationFailure(tc.reason)
		if failure.code != tc.code || failure.message == "" || failure.messageEN == "" {
			t.Errorf("bad failure mapping: %+v", failure)
		}
	}
}

type testNotification struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"`
	Title        string            `json:"title"`
	TitleEN      string            `json:"title_en"`
	Message      string            `json:"message"`
	MessageEN    string            `json:"message_en"`
	ErrorCode    string            `json:"error_code"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	ResourceName string            `json:"resource_name"`
	RetryAction  string            `json:"retry_action"`
	RetryPayload map[string]string `json:"retry_payload"`
	Status       string            `json:"status"`
	Attempts     int               `json:"attempts"`
	UpdatedAt    time.Time         `json:"updated_at"`
	ResolvedAt   *time.Time        `json:"resolved_at"`
}

type testNotificationList struct {
	Notifications []testNotification `json:"notifications"`
	PendingCount  int                `json:"pending_count"`
}

// Use a temporary schema in the explicitly isolated PostgreSQL test database.
// Actual HTTP routes, the file control API fixture, outbox dispatch and SSE
// service all run together; the notification payload is tested at the wire.
func TestAsyncNotificationsPostgres(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL notifications integration")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "async_notifications_test_" + id()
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
	for range 2 {
		if err = migrate(db); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	user, other := id(), id()
	owner, outsider := "notification-owner", "notification-other"
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2),($3,$4)", user, owner, other, outsider)
	exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud',$2,'Cloud','cloud'),($3,'cloud',$4,'Cloud','cloud')`, user, owner, other, outsider)
	a := &app{db: db, root: t.TempDir(), issuer: "https://identity.test", gatewayIP: "127.0.0.1", calls: map[string]callContext{}}

	seedBot := func(name, kind string) string {
		key := id()
		exec(ctx, db, "INSERT INTO bots(user_id,id,name,kind,avatar_file_id,avatar_filename) VALUES($1,$2,$3,$4,'file','avatar.webp')", user, key, name, kind)
		a.ensureBotFiles(user, key, name, "", "")
		return key
	}
	secretary := seedBot("艾拉", "secretary")
	good := seedBot("成功成员", "project")
	active := seedBot("项目经理", "project")
	files := seedBot("附件成员", "project")
	keep := seedBot("会话成员", "project")
	project := id()
	exec(ctx, db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'共享项目')", user, project)
	exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3),($1,$2,$4)", user, project, good, keep)
	seedSession := func(bot, title string) string {
		key := id()
		exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$2,$3,$4)", key, user, bot, title)
		return key
	}
	goodSession := seedSession(good, "成功会话")
	activeSession := seedSession(active, "运行会话")
	filesSession := seedSession(files, "附件会话")
	session := seedSession(keep, "待删除会话")
	seedWorker := func(bot, session string) string {
		key := id()
		exec(ctx, db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,session_id,status) VALUES($1,$2,$3,$4,'cloud','claude','fixture',$5,'running')`, user, key, bot, owner, session)
		return key
	}
	activeWorker := seedWorker(active, activeSession)
	sessionWorker := seedWorker(keep, session)
	fixture := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}}
	fileServer := httptest.NewServer(fixture)
	defer fileServer.Close()
	for _, k := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(k, fileServer.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	headers := func(r *http.Request, op, subject string) {
		for k, v := range map[string]string{
			"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true",
			"X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": subject,
			"X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		} {
			r.Header.Set(k, v)
		}
	}
	h := a.handler()
	call := func(method, path, op, subject, prefer string, body *bytes.Buffer, contentType string, status int) []byte {
		t.Helper()
		if body == nil {
			body = &bytes.Buffer{}
		}
		r := httptest.NewRequest(method, path, body)
		r.RemoteAddr = "127.0.0.1:1234"
		headers(r, op, subject)
		r.Header.Set("Prefer", prefer)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: expected %d got %d: %s", method, path, status, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	upload := func(bot, session string) chatAttachment {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		part, err := form.CreateFormFile("file", "fixture.txt")
		must(err)
		_, err = part.Write([]byte("retained original attachment"))
		must(err)
		must(form.WriteField("bot_id", bot))
		must(form.WriteField("session_id", session))
		must(form.Close())
		var meta attachmentMetadata
		must(json.Unmarshal(call("POST", "/api/v1/attachments", "uploadAttachment", owner, "", &b, form.FormDataContentType(), 201), &meta))
		return readAttachmentMeta(ctx, db, user, meta.ID, false)
	}
	upload(good, goodSession)
	activeMeta := upload(active, activeSession)
	fileMeta := upload(files, filesSession)
	upload(keep, session)
	fixture.check(t, 4)
	before := a.cloudStorage(ctx, db, user).UsedBytes

	// Clear fixture creation events before establishing a real HTTP SSE stream.
	exec(ctx, db, "DELETE FROM event_outbox")
	bus := &eventbus.Memory{}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	for deadline := time.Now().Add(3 * time.Second); !hub.Ready(); {
		if time.Now().After(deadline) {
			t.Fatal("notification hub not ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	sse := httptest.NewServer(notification.Service{Hub: hub, Authenticate: notification.GatewayAuth(db, a.gatewayIP, a.issuer)}.Handler())
	defer sse.Close()
	streamCtx, stopStream := context.WithCancel(ctx)
	defer stopStream()
	req, err := http.NewRequestWithContext(streamCtx, "GET", sse.URL+"/notifications/stream", nil)
	must(err)
	headers(req, "streamWorkspaceEvents", owner)
	resp, err := sse.Client().Do(req)
	must(err)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE returned %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	if !scanner.Scan() || scanner.Text() != "event: ready" {
		t.Fatal("missing SSE ready")
	}
	events := make(chan eventbus.Event, 128)
	go func() {
		defer close(events)
		eventName := "ready"
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				eventName = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") && eventName != "ready" {
				var e eventbus.Event
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e); err != nil || e.Type != eventName {
					t.Errorf("invalid SSE data: %s", line)
					return
				}
				select {
				case events <- e:
				case <-streamCtx.Done():
					return
				}
			}
		}
	}()
	go eventbus.RunOutbox(ctx, db, bus)
	exec(ctx, db, "INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('toast',$1,'bot',$2,'{}')", other, id())
	var observed []eventbus.Event
	wait := func(kind, resource string) eventbus.Event {
		t.Helper()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("SSE disconnected")
				}
				observed = append(observed, e)
				if e.UserID != user {
					t.Fatal("SSE leaked another user's events")
				}
				if e.Type == kind && (resource == "" || e.ResourceID == resource) {
					return e
				}
			case <-deadline.C:
				t.Fatalf("missing SSE %s %s; received %+v", kind, resource, observed)
			}
		}
	}
	waitNotice := func(kind, key, target, code string, attempts int, status string) testNotification {
		t.Helper()
		e := wait(kind, key)
		var n testNotification
		must(json.Unmarshal(e.Payload, &n))
		if e.ResourceType != "notification" || e.ResourceID != n.ID || n.ResourceID != target || n.ErrorCode != code ||
			n.Attempts != attempts || n.Status != status || n.Title == "" || n.TitleEN == "" || n.Message == "" || n.MessageEN == "" ||
			(status == "pending" && n.ResolvedAt != nil) || (status != "pending" && n.ResolvedAt == nil) {
			t.Fatalf("wrong notification SSE payload: %s", e.Payload)
		}
		return n
	}
	waitToast := func(kind, key, name, resolved string) {
		t.Helper()
		e := wait("toast", key)
		var body map[string]string
		must(json.Unmarshal(e.Payload, &body))
		if body["kind"] != kind || body["resource_id"] != key || body["resource_name"] != name || body["resource_type"] != e.ResourceType ||
			body["resolved_notification_id"] != resolved || body["title"] == "" || body["title_en"] == "" || body["message"] == "" || body["message_en"] == "" {
			t.Fatalf("wrong toast SSE payload: %s", e.Payload)
		}
	}
	deleteBot := func(bot, subject, prefer string, status int) []byte {
		t.Helper()
		path := "/api/v1/bots/" + bot
		if prefer == "" {
			path += "?async=1"
		}
		return call("DELETE", path, "delete_bots", subject, prefer, nil, "", status)
	}
	list := func(subject, status string) testNotificationList {
		t.Helper()
		var result testNotificationList
		must(json.Unmarshal(call("GET", "/api/v1/notifications"+status, "listNotifications", subject, "", nil, "", 200), &result))
		return result
	}
	retry := func(key, subject string, status int) {
		t.Helper()
		raw := call("POST", "/api/v1/notifications/"+key+"/retry", "retryNotification", subject, "", nil, "", status)
		if status == 202 {
			var result map[string]string
			must(json.Unmarshal(raw, &result))
			if result["status"] != "accepted" || result["notification_id"] != key {
				t.Fatal(result)
			}
		}
	}
	dismiss := func(key, subject string, status int) {
		t.Helper()
		call("POST", "/api/v1/notifications/"+key+"/dismiss", "dismissNotification", subject, "", nil, "", status)
	}
	assertRestored := func(bot string) {
		t.Helper()
		if !exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NULL", user, bot) {
			t.Fatal("failed member deletion did not clear deleting_at")
		}
	}
	deleteBot(id(), owner, "", 404)
	deleteBot(good, outsider, "", 404)
	if raw := deleteBot(secretary, owner, "", 403); !bytes.Contains(raw, []byte("SECRETARY_PROTECTED: 艾拉是受保护的默认派派，无法删除")) {
		t.Fatal(string(raw))
	}

	// The operation returns 202 while the worker waits on a quota lease. A
	// second HTTP request must not start another deletion.
	func() {
		unlock := a.quotaWriteLock(ctx, user)
		defer unlock()
		var result map[string]string
		must(json.Unmarshal(deleteBot(good, owner, "respond-async", 202), &result))
		if result["status"] != "accepted" || result["bot_id"] != good || result["bot_name"] != "成功成员" {
			t.Fatal(result)
		}
		if !exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", user, good) {
			t.Fatal("deletion not visibly marked before response")
		}
		wait("bot.updated", good)
		deleteBot(good, owner, "", 409)
		call("DELETE", "/api/v1/bots/"+good, "delete_bots", owner, "", nil, "", 409)
	}()
	wait("bot.deleted", good)
	waitToast("bot.delete", good, "成功成员", "")
	if exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2", user, good) ||
		exists(ctx, db, "SELECT 1 FROM session_attachments WHERE user_id=$1 AND bot_id=$2", user, good) ||
		exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1", goodSession) ||
		!exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND id=$2", user, project) ||
		a.cloudStorage(ctx, db, user).UsedBytes >= before {
		t.Fatal("member, attachments, project or quota did not converge")
	}
	if _, err := os.Stat(filepath.Join(a.root, user, "bots", good)); !os.IsNotExist(err) {
		t.Fatal("member directory was not cleaned")
	}
	fixture.check(t, 3)
	if exists(ctx, db, "SELECT 1 FROM user_notifications") {
		t.Fatal("a successful deletion must never insert a notification")
	}

	deleteBot(active, owner, "", 202)
	n := waitNotice("notification.created", "", active, "ACTIVE_WORKERS_EXIST", 1, "pending")
	if n.Kind != "bot.delete" || n.RetryAction != "bot.delete" || n.ResourceType != "bot" ||
		n.ResourceName != "项目经理" || n.RetryPayload["bot_id"] != active || n.RetryPayload["bot_name"] != "项目经理" {
		t.Fatal(n)
	}
	assertRestored(active)
	var workspace testNotificationList
	must(json.Unmarshal(call("GET", "/api/v1/workspace", "workspaceSnapshot", owner, "", nil, "", 200), &workspace))
	if len(workspace.Notifications) != 1 || workspace.Notifications[0].ID != n.ID {
		t.Fatal("workspace did not include the pending notification")
	}
	if got := list(owner, ""); got.PendingCount != 1 || len(got.Notifications) != 1 {
		t.Fatal(got)
	}
	if got := list(outsider, "?status=all"); got.PendingCount != 0 || len(got.Notifications) != 0 {
		t.Fatal("notification list leaked account data")
	}
	retry(n.ID, outsider, 404)
	dismiss(n.ID, outsider, 404)
	retry(n.ID, owner, 202)
	n2 := waitNotice("notification.updated", n.ID, active, "ACTIVE_WORKERS_EXIST", 2, "pending")
	if !n2.UpdatedAt.After(n.UpdatedAt) || list(owner, "").PendingCount != 1 {
		t.Fatal("repeat failure did not update the original record")
	}
	assertRestored(active)
	exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE user_id=$1 AND id=$2", user, activeWorker)
	// A completed callback is still live work until its consumer settles it.
	exec(ctx, db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1 AND status='pending'", activeWorker)
	fixture.mu.Lock()
	fixture.failDeleteID = activeMeta.Object.ID
	fixture.mu.Unlock()
	retry(n.ID, owner, 202)
	n3 := waitNotice("notification.updated", n.ID, active, "ATTACHMENT_CLEANUP_FAILED", 3, "pending")
	if n3.Message == n2.Message || n3.MessageEN == n2.MessageEN {
		t.Fatal("retry failure did not refresh the reason in both languages")
	}
	assertRestored(active)
	fixture.mu.Lock()
	fixture.failDeleteID = ""
	fixture.mu.Unlock()
	retry(n.ID, owner, 202)
	waitNotice("notification.updated", n.ID, active, "ATTACHMENT_CLEANUP_FAILED", 3, "resolved")
	waitToast("bot.delete", active, "项目经理", n.ID)
	if list(owner, "").PendingCount != 0 || exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2", user, active) {
		t.Fatal("retry did not resolve the original failure and delete the member")
	}
	retry(n.ID, owner, 409)

	// Remote deletion failure must retain the original and quota, and
	// restore the member instead of allowing DB cascade to orphan the file.
	fixture.mu.Lock()
	fixture.failDeleteID = fileMeta.Object.ID
	fixture.mu.Unlock()
	before = a.cloudStorage(ctx, db, user).UsedBytes
	deleteBot(files, owner, "", 202)
	failedFile := waitNotice("notification.created", "", files, "ATTACHMENT_CLEANUP_FAILED", 1, "pending")
	assertRestored(files)
	if !exists(ctx, db, "SELECT 1 FROM session_attachments WHERE user_id=$1 AND id=$2", user, fileMeta.ID) ||
		a.cloudStorage(ctx, db, user).UsedBytes != before {
		t.Fatal("failed remote cleanup released attachment metadata or quota")
	}
	fixture.check(t, 2)
	retry(failedFile.ID, owner, 202)
	waitNotice("notification.updated", failedFile.ID, files, "ATTACHMENT_CLEANUP_FAILED", 2, "pending")
	assertRestored(files)
	dismiss(failedFile.ID, owner, 200)
	waitNotice("notification.updated", failedFile.ID, files, "ATTACHMENT_CLEANUP_FAILED", 2, "dismissed")
	if got := list(owner, "?status=pending"); got.PendingCount != 0 || len(got.Notifications) != 0 {
		t.Fatal(got)
	}
	if got := list(owner, "?status=all"); got.PendingCount != 0 || len(got.Notifications) != 2 || got.Notifications[0].ID != failedFile.ID {
		t.Fatal(got)
	}
	dismiss(failedFile.ID, owner, 409)

	// A new failure after dismissing is a new notification. Retrying after
	// the file server recovers deletes the retained attachment and member.
	deleteBot(files, owner, "", 202)
	fresh := waitNotice("notification.created", "", files, "ATTACHMENT_CLEANUP_FAILED", 1, "pending")
	if fresh.ID == failedFile.ID {
		t.Fatal("dismissed notification was resurrected")
	}
	fixture.mu.Lock()
	fixture.failDeleteID = ""
	fixture.mu.Unlock()
	retry(fresh.ID, owner, 202)
	waitNotice("notification.updated", fresh.ID, files, "ATTACHMENT_CLEANUP_FAILED", 1, "resolved")
	waitToast("bot.delete", files, "附件成员", fresh.ID)
	fixture.check(t, 1)

	// session.delete is a separate retryable async job, preserving its bot.
	call("DELETE", "/api/v1/sessions/"+session+"?async=1", "deleteChatSession", owner, "", nil, "", 202)
	sn := waitNotice("notification.created", "", session, "ACTIVE_WORKERS_EXIST", 1, "pending")
	if sn.Kind != "session.delete" || sn.RetryAction != "session.delete" || sn.RetryPayload["session_id"] != session ||
		!exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND deleting_at IS NULL", session) {
		t.Fatal("session failure was not recorded and restored", sn)
	}
	exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE user_id=$1 AND id=$2", user, sessionWorker)
	exec(ctx, db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1 AND status='pending'", sessionWorker)
	retry(sn.ID, owner, 202)
	waitNotice("notification.updated", sn.ID, session, "ACTIVE_WORKERS_EXIST", 1, "resolved")
	waitToast("session.delete", session, "待删除会话", sn.ID)
	if exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1", session) || !exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2", user, keep) {
		t.Fatal("session retry did not remove only the session")
	}
	fixture.check(t, 0)

	// A disk cleanup error must not hard-delete the member. Exercise a local
	// permissions failure on non-root runners; root bypasses the mode bits.
	if os.Geteuid() != 0 {
		diskBot := seedBot("磁盘成员", "project")
		diskSession := seedSession(diskBot, "磁盘会话")
		diskWorker := seedWorker(diskBot, diskSession)
		exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE user_id=$1 AND id=$2", user, diskWorker)
		exec(ctx, db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1 AND status='pending'", diskWorker)
		dir := filepath.Join(a.root, user, "bots", diskBot, "fixture")
		must(os.MkdirAll(dir, 0700))
		must(os.WriteFile(filepath.Join(dir, "result.txt"), []byte("fixture"), 0600))
		must(os.Chmod(dir, 0500))
		defer os.Chmod(dir, 0700)
		deleteBot(diskBot, owner, "", 202)
		disk := waitNotice("notification.created", "", diskBot, "STORAGE_CLEANUP_FAILED", 1, "pending")
		assertRestored(diskBot)
		if !exists(ctx, db, "SELECT 1 FROM workers WHERE user_id=$1 AND id=$2", user, diskWorker) {
			t.Fatal("disk cleanup failure lost worker row")
		}
		must(os.Chmod(dir, 0700))
		retry(disk.ID, owner, 202)
		waitNotice("notification.updated", disk.ID, diskBot, "STORAGE_CLEANUP_FAILED", 1, "resolved")
		waitToast("bot.delete", diskBot, "磁盘成员", disk.ID)
	}

	// A restart after accepting but before completing an operation converts
	// its marker to a retryable failure once and does not replay deletion.
	restartBot := seedBot("中断成员", "project")
	tx(ctx, db, func(t *sql.Tx) {
		notificationLock(ctx, t, user)
		a.claimDeletion(ctx, t, actor{Subject: owner, UserID: user}, "bot", restartBot)
	})
	a.recoverAsyncDeletions(ctx)
	restart := waitNotice("notification.created", "", restartBot, "OPERATION_INTERRUPTED", 1, "pending")
	assertRestored(restartBot)
	a.recoverAsyncDeletions(ctx)
	if got := list(owner, ""); got.PendingCount != 1 || got.Notifications[0].Attempts != 1 {
		t.Fatal("restart recovery was not idempotent", got)
	}
	retry(restart.ID, owner, 202)
	waitNotice("notification.updated", restart.ID, restartBot, "OPERATION_INTERRUPTED", 1, "resolved")
	waitToast("bot.delete", restartBot, "中断成员", restart.ID)

	// Preserve synchronous deletion, including when it satisfies a previous
	// async failure. Retrying that now-absent target resolves the old notice.
	staleBot := seedBot("已另行删除", "project")
	staleSession := seedSession(staleBot, "历史会话")
	staleWorker := seedWorker(staleBot, staleSession)
	deleteBot(staleBot, owner, "", 202)
	stale := waitNotice("notification.created", "", staleBot, "ACTIVE_WORKERS_EXIST", 1, "pending")
	exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE user_id=$1 AND id=$2", user, staleWorker)
	exec(ctx, db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1 AND status='pending'", staleWorker)
	call("DELETE", "/api/v1/bots/"+staleBot, "delete_bots", owner, "", nil, "", 204)
	retry(stale.ID, owner, 202)
	waitNotice("notification.updated", stale.ID, staleBot, "ACTIVE_WORKERS_EXIST", 1, "resolved")
	waitToast("bot.delete", staleBot, "已另行删除", stale.ID)

	// The generic failure hook can store a non-retryable operation without
	// introducing a successful record or a new endpoint.
	op := asyncOperation{kind: "project.memory_sync", resourceType: "project", resourceID: project, resourceName: "共享项目"}
	a.finishAsyncFailure(user, op, operationFailure(os.ErrPermission))
	pn := waitNotice("notification.created", "", project, "INTERNAL_ERROR", 1, "pending")
	if pn.RetryAction != "" || pn.Kind != "project.memory_sync" {
		t.Fatal(pn)
	}
	retry(pn.ID, owner, 400)
	dismiss(pn.ID, owner, 200)
	waitNotice("notification.updated", pn.ID, project, "INTERNAL_ERROR", 1, "dismissed")
	if got := list(owner, ""); got.PendingCount != 0 || len(got.Notifications) != 0 {
		t.Fatal(got)
	}
	// Pending rows are an authoritative snapshot; only history is paged.
	exec(ctx, db, `INSERT INTO user_notifications(user_id,id,kind,title,message,updated_at) SELECT $1,md5(i::text),'fixture','title','message',now()+i*interval '1 second' FROM generate_series(1,101) i`, user)
	got := list(owner, "")
	if got.PendingCount != 101 || len(got.Notifications) != 101 || !got.Notifications[0].UpdatedAt.After(got.Notifications[100].UpdatedAt) {
		t.Fatal("notification limit/order/count mismatch")
	}
	if history := list(owner, "?status=all"); len(history.Notifications) != 100 || history.PendingCount != 101 {
		t.Fatal("history limit/order/count mismatch")
	}
}
