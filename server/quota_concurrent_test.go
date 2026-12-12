package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/storageusage"
)

func TestQuotaBusyBackoffAndCancellation(t *testing.T) {
	a := app{}
	user := id()
	token := a.storageLease(context.Background(), user)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	if _, err := a.tryStorageLease(ctx, user); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	time.AfterFunc(80*time.Millisecond, func() { a.releaseWriter(token) })
	next := a.storageLease(context.Background(), user)
	defer a.releaseWriter(next)
	if next == token {
		t.Fatal("reused grant")
	}
}
func TestQuotaConcurrentProjectMemoryAndCloudWork(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	api := foregroundTestAPI{t, a, f.p, f.bots[0], f.origin}
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	rt := setupQueueRuntime(t, a)
	defer rt.releaseAll()
	rt.hold("long inference")
	done := api.asyncSend("long inference")
	rt.next("long inference")
	f.worker(f.origin, f.bots[0], "cloud", "running")
	f.worker(f.origin, f.bots[0], "cloud", "running")
	api.call(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "projects") }, "PATCH", f.project, `{"description":"并行项目编辑"}`, "", 200)
	token := personalUpkeepToken(f, f.origin)
	f.tool(token, "remember_fact", map[string]any{"fact": "并行记忆"}, 200)
	lease := a.storageLease(ctx, f.p.UserID)
	a.checkQuota(ctx, a.db, f.p.UserID, 32)
	must(a.storeReport(ctx, f.p.UserID, "worker", time.Now().UnixNano(), 32))
	a.releaseWriter(lease)
	f.fact("SELECT 1 FROM projects WHERE id=$1 AND description='并行项目编辑'", f.project)
	f.fact("SELECT 1 FROM workers WHERE session_id=$1 AND status='running' GROUP BY session_id HAVING count(*)=2", f.origin)
	if !strings.Contains(memoryContents(t, filepath.Join(a.root, f.p.UserID, "bots", f.bots[0], "MEMORY.md")), "并行记忆") {
		t.Fatal("memory not persisted")
	}
	rt.release("long inference")
	assertAsyncCode(t, done, 200)
	files, err := storageusage.FileBytes(ctx, filepath.Join(a.root, f.p.UserID))
	must(err)
	metadata, err := storageusage.MetadataBytes(ctx, a.db, f.p.UserID)
	must(err)
	if got := a.cloudStorage(ctx, a.db, f.p.UserID); got.UsedBytes != files+metadata+32 {
		t.Fatal(got)
	}
}
