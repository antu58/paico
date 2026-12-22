package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestForegroundAccountFairness(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, d := f.ctx, f.a.db, f.a.foregroundDispatcher()
	enqueue := func(p actor, bot string) string {
		s := f.a.createChatSession(ctx, db, p, bot, "queue")
		api := foregroundTestAPI{t, f.a, p, bot, s}
		return api.call(f.a.plainChat, "POST", bot, string(mustJSON(map[string]any{"client_message_id": id(), "session_id": s, "explicit_queue": true, "message": "queued input"})), "", 202)["message_id"].(string)
	}
	other := actor{UserID: id(), Subject: id(), Expires: f.p.Expires}
	otherBot := id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", other.UserID, other.Subject)
	seedTestHost(ctx, db, other.UserID)
	exec(ctx, db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'other','seed','seed.webp')`, other.UserID, otherBot)
	f.a.connectTestHost(t, other)
	// Same-account backlog predates every other input. Concurrent claims
	// can consume at most one slot for it, and must retain account FIFO.
	var backlog []string
	for range 4 {
		backlog = append(backlog, enqueue(f.p, f.bots[0]))
	}
	short := enqueue(other, otherBot)
	out := make(chan *foregroundJob, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { out <- d.claim(ctx) })
	}
	wg.Wait()
	close(out)
	var busy, quick *foregroundJob
	for j := range out {
		switch {
		case j == nil:
		case j.messageID == short && quick == nil:
			quick = j
		case j.messageID == backlog[0] && busy == nil:
			busy = j
		default:
			t.Fatalf("extra or out-of-order claim %+v", j)
		}
	}
	if busy == nil || quick == nil || d.claim(ctx) != nil {
		t.Fatal("a single account occupied another account's slot or blocked its claim")
	}
	finish := func(j *foregroundJob) {
		t.Helper()
		if !f.a.finishPlainChat(j.p, j.session, j.turn, "reply", "", true) {
			t.Fatal("claim was not active")
		}
	}
	finish(quick)
	finish(busy)

	// Exercise rotation with both accounts runnable, even when a single
	// slot frees up at a time.
	enqueue(other, otherBot)
	enqueue(other, otherBot)
	first := d.claim(ctx)
	finish(first)
	second := d.claim(ctx)
	if second == nil || first.p.UserID == second.p.UserID {
		t.Fatal("did not rotate between available accounts")
	}
	finish(second)

	// Hold the next account's lock. Claim must skip it without waiting.
	enqueue(other, otherBot)
	blocker, err := db.BeginTx(ctx, nil)
	must(err)
	defer blocker.Rollback()
	userLock(ctx, blocker, first.p.UserID)
	shortCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if next := d.claim(shortCtx); next == nil || next.p.UserID != second.p.UserID {
		t.Fatal("a busy account blocked an unrelated claim")
	}
}
