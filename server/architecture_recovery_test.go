package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/storageusage"
)

func TestCoreLeadershipAllowsResourceInitialization(t *testing.T) {
	db := connectorTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	leader, err := acquireCoreLock(ctx, db)
	must(err)
	defer releaseCoreLock(leader)
	// Resource starts on another session, even when Core is already serving.
	other, err := db.BeginTx(ctx, nil)
	must(err)
	defer other.Rollback()
	if _, err := other.ExecContext(ctx, "SELECT pg_advisory_xact_lock(4075140)"); err != nil {
		t.Fatalf("resource initialization blocked by core: %v", err)
	}
	must(checkCoreLock(ctx, leader))
}

func TestCoreLeadershipExcludesRecoveryAndStopsOnLoss(t *testing.T) {
	f := newCollaborationFixture(t)
	leader, err := acquireCoreLock(f.ctx, f.a.db)
	must(err)
	defer releaseCoreLock(leader)
	must(checkCoreLock(f.ctx, leader))
	wait, cancel := context.WithTimeout(f.ctx, 125*time.Millisecond)
	defer cancel()
	if other, err := acquireCoreLock(wait, f.a.db); err == nil {
		releaseCoreLock(other)
		t.Fatal("second Core entered startup recovery")
	}
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", f.origin, f.turn)
	ctx, stop := context.WithCancel(f.ctx)
	defer stop()
	go monitorCoreLock(ctx, leader, stop)
	exec(f.ctx, leader, "SELECT pg_advisory_unlock($1)", coreLeaderKey)
	select {
	case <-ctx.Done():
	case <-time.After(4 * time.Second):
		t.Fatal("lost lock not detected")
	}
	next, err := acquireCoreLock(f.ctx, f.a.db)
	must(err)
	releaseCoreLock(next)
}

func TestPreferenceFailureAndStartupLeaseIsolation(t *testing.T) {
	f, dir, _ := personalFixture(t)
	a := f.a
	a.measureFiles = func(context.Context, string) (int64, error) { return 0, os.ErrPermission }
	a.queuePreference(nodePreference{user: f.p.UserID, bot: f.bots[0], node: "desk", engine: "claude"})
	queueEventually(t, func() bool {
		a.preferences.mu.Lock()
		defer a.preferences.mu.Unlock()
		return a.preferences.running == 0
	})
	f.fact("SELECT 1 FROM bots WHERE id=$1 AND last_node_id IS NULL", f.bots[0])
	a.measureFiles = nil
	token := a.storageLease(f.ctx, f.p.UserID)
	another, bot := id(), id()
	exec(f.ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,$1)", another)
	exec(f.ctx, a.db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Repair','seed','seed.webp')", another, bot)
	file := filepath.Join(dir, "MEMORY.md")
	before := memoryContents(t, file)
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(a.runtimeQuotaRelease)))
	defer srv.Close()
	_ = a.projectNotes(f.ctx, a.db, another, bot)
	if _, err := os.Stat(filepath.Join(a.root, another, "bots", bot, "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("projection created a file")
	}
	req, err := http.NewRequest("POST", srv.URL, strings.NewReader(string(mustJSON(map[string]string{"lease": token, "user_id": f.p.UserID}))))
	must(err)
	req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
	resp, err := srv.Client().Do(req)
	must(err)
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	if memoryContents(t, file) != before {
		t.Fatal("project query touched memory")
	}
}

func TestMemoryQuotaOneScanAndReadDegradation(t *testing.T) {
	f, _, _ := personalFixture(t)
	a := f.a
	var scans atomic.Int32
	a.measureFiles = func(ctx context.Context, root string) (int64, error) {
		scans.Add(1)
		return storageusage.FileBytes(ctx, root)
	}
	f.tool(personalUpkeepToken(f, ""), "remember_fact", map[string]any{"fact": "保留预算", "topic": "budget", "detail": "单次扫描"}, 200)
	if scans.Load() != 1 {
		t.Fatalf("got %d walks", scans.Load())
	}
	cached := a.reportedStorage(f.ctx, f.p.UserID)
	actual, err := storageusage.FileBytes(f.ctx, filepath.Join(a.root, f.p.UserID))
	must(err)
	if cached.BotUsedBytes != actual || actual == 0 {
		t.Fatalf("report=%+v actual=%d", cached, actual)
	}
	a.measureFiles = func(context.Context, string) (int64, error) { return 0, os.ErrPermission }
	if a.reportedStorage(f.ctx, f.p.UserID) != cached {
		t.Fatal("lost last good storage report")
	}
	api := foregroundTestAPI{t, a, f.p, f.bots[0], f.origin}
	if got := api.call(a.workspaceSnapshot, "GET", "", "", "", 200); got["nodes"] == nil {
		t.Fatal("workspace unavailable")
	}
	api.call(a.memory, "POST", f.bots[0], `{"content":"quota unavailable"}`, "", 503)
	release := a.fileLocks.lock(f.p.UserID)
	defer release()
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		defer a.fileLocks.lock("other")()
		a.callsMu.Lock()
		a.callsMu.Unlock()
		a.nodesMu.Lock()
		a.nodesMu.Unlock()
	}()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("file write blocked unrelated account or callbacks")
	}
}

func TestForegroundPersistenceRetryAndOnlineRecovery(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	exec(ctx, a.db, `CREATE SEQUENCE reject_first;
 CREATE FUNCTION reject_first_reply() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN IF NEW.role='assistant' AND nextval('reject_first')=1 THEN RAISE EXCEPTION 'injected failure';END IF;RETURN NEW;END $$;
 CREATE TRIGGER fail_reply BEFORE INSERT ON session_messages FOR EACH ROW EXECUTE FUNCTION reject_first_reply()`)
	rt := setupQueueRuntime(t, a)
	api := foregroundTestAPI{t, a, f.p, f.bots[0], f.origin}
	api.send("only once", "queue", nil, 200)
	req := rt.next("only once")
	if len(rt.requests) != 0 {
		t.Fatal("repeated inference")
	}
	reply := foregroundReplyID(f.origin, req.Turn)
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND content='reply only once'", reply)
	f.fact("SELECT 1 FROM reject_first WHERE last_value=2")
	if !a.finishForegroundReply(f.p, f.origin, req.Turn, reply, chatModelReply{Text: "ignored"}, true) {
		t.Fatal("failed commit verification")
	}
	f.fact("SELECT 1 FROM reject_first WHERE last_value=2")
	// Simulate a committed reply with stale ownership. Keep the original result.
	expire := func(turn string) {
		exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running',active_turn_expires_at=now()-interval '1 second' WHERE id=$1", f.origin, turn)
	}
	expire(req.Turn)
	a.reapForegroundTurns(ctx)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", f.origin)
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'", reply)
	orphan := id()
	expire(orphan)
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content,turn_id,status) VALUES($1,$2,'user','recover',$3,'sending')", id(), f.origin, orphan)
	if ok, err := a.extendForegroundTurn(ctx, f.p.UserID, f.origin, orphan); err != nil || ok {
		t.Fatal("expired turn renewed", err)
	}
	if a.finishPlainChat(f.p, f.origin, orphan, "late", "", true) {
		t.Fatal("expired turn published a reply")
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_expires_at=now()+interval '1 minute' WHERE id=$1", f.origin)
	if ok, err := a.extendForegroundTurn(ctx, f.p.UserID, f.origin, orphan); err != nil || !ok {
		t.Fatal(err)
	}
	a.recoverForegroundTurn(ctx, expiredForeground{f.p, f.origin, orphan})
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", f.origin, orphan)
	expire(orphan)
	a.reapForegroundTurns(ctx)
	f.fact("SELECT 1 FROM session_messages WHERE turn_id=$1 AND status='failed' AND error LIKE '%超时%'", orphan)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", f.origin)
}

func TestUploadTransferHoldsNoAccountTransaction(t *testing.T) {
	f := newCollaborationFixture(t)
	files := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}}
	var checked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/chunks/") {
			tx(f.ctx, f.a.db, func(q *sql.Tx) {
				var granted bool
				must(q.QueryRow("SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", f.p.UserID).Scan(&granted))
				checked.Store(granted)
			})
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()
	for _, name := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(name, srv.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.upload("test.txt", "sample")
	if !checked.Load() {
		t.Fatal("account lock held during transfer")
	}
}
