package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func personalFixture(t *testing.T) (*collaborationFixture, string, string) {
	t.Helper()
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	f := newCollaborationFixture(t)
	mid := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input) VALUES($1,$2,'user','用简体中文',$3,'{"owner_workbench":true}')`, mid, f.origin, f.turn)
	return f, filepath.Join(f.a.root, f.p.UserID, "bots", f.bots[0]), mid
}
func TestLegacyMemoryReplacementPreservesManagedOrder(t *testing.T) {
	a := &app{}
	const skipped = "- 2026-12-08 暂不关联的项目位置：目录"
	block := projectMemoryStart + "- [P-001] 项目\n" + projectMemoryEnd
	old := "# Memory\n旧事实\n" + skipped + "\n" + block
	for _, submitted := range []string{"# Memory\n新事实\n" + block, "# Memory\n新事实\n" + block + "\n" + skipped} {
		if got := a.checkedMemoryReplacement(old, submitted); got != "# Memory\n新事实\n"+skipped+"\n"+block {
			t.Fatal(got)
		}
	}
}

func TestNightlyExcerptDoesNotSkipUnconsumedMessages(t *testing.T) {
	f, _, mid := personalFixture(t)
	ctx, a, user, bot := f.ctx, f.a, f.p.UserID, f.bots[0]
	exec(ctx, a.db, "DELETE FROM session_messages WHERE id=$1", mid)
	start := time.Now().Add(-time.Hour).Truncate(time.Microsecond)
	for i := 0; i < 105; i++ {
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,created_at,queue_input)
			VALUES($1,$2,'user',$3,'sent',$4,'{"owner_workbench":true}')`, id(), f.origin, fmt.Sprintf("fact-%03d %s", i, strings.Repeat("x", 2048)), start.Add(time.Duration(i)*time.Second))
	}
	first, mark := a.upkeepExcerpt(ctx, a.db, user, bot, nil, 4100)
	if mark == nil || !strings.Contains(first, "fact-000") || strings.Contains(first, "fact-104") || !mark.Before(start.Add(104*time.Second)) {
		t.Fatalf("nightly skipped earliest messages: mark %v", mark)
	}
	next, nextMark := a.upkeepExcerpt(ctx, a.db, user, bot, mark, 4100)
	if nextMark == nil || !nextMark.After(*mark) || strings.Contains(next, "fact-000") || !strings.Contains(next, fmt.Sprintf("fact-%03d", int(mark.Sub(start)/time.Second)+1)) {
		t.Fatalf("next batch skipped pending messages: %v", nextMark)
	}
}
