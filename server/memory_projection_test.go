package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoryNarrowPatchAndAppend(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "memory", "reports.md")
	must(os.MkdirAll(filepath.Dir(path), 0700))
	var b strings.Builder
	for n := 1; n <= 100; n++ {
		fmt.Fprintf(&b, "## 周报 %d\n\n%s\n", n, strings.Repeat(fmt.Sprintf("第%d个项目的周报先列风险，再列下一步。", n), 5))
	}
	original := b.String()
	must(os.WriteFile(path, []byte(original), 0600))
	call := func(args map[string]any, want int) map[string]any {
		t.Helper()
		return f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": args}, want)
	}
	directory := call(map[string]any{"op": "find", "topic": "reports"}, 200)
	if directory["content"] != nil || directory["next_offset"] == nil || strings.Contains(string(mustJSON(directory)), "先列风险") {
		t.Fatal("unbounded topic")
	}
	read := call(map[string]any{"op": "find", "topic": "reports", "query": "第42个项目"}, 200)
	sections := read["sections"].([]any)
	if len(sections) != 1 || len(mustJSON(read)) >= 800 {
		t.Fatal("query not narrow")
	}
	hit := sections[0].(map[string]any)
	old := "第42个项目的周报先列风险"
	patch := map[string]any{"op": "update", "topic": "reports", "old_text": old, "text": "新增"}
	if got := call(patch, 409); !strings.Contains(string(mustJSON(got)), "不唯一") {
		t.Fatal(got)
	}
	patch["section_id"], patch["rev"] = hit["section_id"], 1
	call(patch, 409)
	patch["old_text"] = "周报 42\n\n" + old
	patch["text"] = "周报 42\n\n  核对结论 "
	updated := call(patch, 200)
	if updated["id"] != hit["entry_id"] || updated["rev"] != float64(2) || updated["status"] != "saved" {
		t.Fatal(updated)
	}
	expected := strings.Replace(original, patch["old_text"].(string), patch["text"].(string), 1)
	if memoryContents(t, path) != expected {
		t.Fatal("patch drift")
	}
	patch["text"] = "stale"
	call(patch, 409)
	call(map[string]any{"op": "update", "topic": "reports", "old_text": "核对结论", "text": "核对验收"}, 200)
	expected = strings.Replace(expected, "核对结论", "核对验收", 1)
	call(map[string]any{"op": "add", "topic": "reports", "text": "留存新节"}, 200)
	if !strings.HasPrefix(memoryContents(t, path), expected+"## ") {
		t.Fatal("append drift")
	}
	call(map[string]any{"op": "add", "topic": "archive-other", "text": "保留卷"}, 400)
}

func TestMemoryTombstoneFreshInstruction(t *testing.T) {
	f, dir, mid := personalFixture(t)
	const fact = "每周一核对里程碑"
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, "请记住"+fact)
	save := func(txt string, status int) map[string]any {
		return f.tool(f.sender, "save_memory", map[string]any{"note": txt}, status)
	}
	saved := save(fact, 200)
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": fact}, 200)
	f.fact("SELECT FROM memory_tombstones WHERE user_id=$1 AND bot_id=$2 AND entry_id=$3 AND revision=1", f.p.UserID, f.bots[0], saved["id"])
	const variant = "- 2001-01-01 每周一  核对  里程碑"
	save(variant, 409)
	up := personalUpkeepToken(f, f.origin)
	f.tool(up, "remember_fact", map[string]any{"fact": variant}, 409)
	f.tool(up, "remember_fact", map[string]any{"fact": "资料", "topic": "topic", "detail": variant}, 409)
	f.tool(up, "remember_fact", map[string]any{"fact": "资料", "topic": "archive-bad"}, 400)
	if strings.Contains(memoryContents(t, filepath.Join(dir, "MEMORY.md")), "里程碑") {
		t.Fatal("resurrected")
	}
	for _, message := range []string{"整理今天的工作", "请重新记住：" + fact} {
		f.nextWorkspaceTurn()
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input,created_at)
    VALUES($1,$2,'user',$3,$4,'{"owner_workbench":true}',clock_timestamp())`, id(), f.origin, message, f.turn)
		if strings.HasPrefix(message, "整理") {
			save(fact, 409)
		} else if save(fact, 200)["status"] != "saved" {
			t.Fatal("fresh consent lost")
		}
	}
}

func TestMemoryAmbiguousDatedLineAndStaleBackup(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	const line = "- 2020-01-02 合成旧事实"
	old := memoryContents(t, path) + line + "\n" + line + "\n"
	importTestIndex(f, path, old)
	got := f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": line}, 200)
	if got["status"] != "rejected" || memoryContents(t, path) != old {
		t.Fatal("ambiguous dated fact modified")
	}
	rows := f.tool(f.sender, "read_memory_index", map[string]any{"query": "合成旧事实"}, 200)["entries"].([]any)
	for _, r := range rows {
		f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "entry_id": r.(map[string]any)["entry_id"], "expected_revision": 1, "note": "撤回"}, 200)
	}
	f.tool(f.sender, "read_memory_index", nil, 200)
	must(os.WriteFile(path, []byte(old), 0600))
	f.tool(f.sender, "read_memory_index", nil, 409)
}

func TestMemoryOwnerLocksAllowOnlyLosslessDemotion(t *testing.T) {
	f, dir, mid := personalFixture(t)
	save := func(fact string) any { return f.tool(f.sender, "save_memory", map[string]any{"note": fact}, 200)["id"] }
	ordinary := save("异地验收规则")
	prior := save("既有记录")
	f.nextWorkspaceTurn()
	mid = id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input)
    VALUES($1,$2,'user','请锁定：既有记录',$3,'{"owner_workbench":true}')`, mid, f.origin, f.turn)
	if save("既有记录") != prior {
		t.Fatal("lock changed identity")
	}
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND revision=2 AND owner_locked AND status='current'", prior)
	legacy := save("历史材料")
	exec(f.ctx, f.a.db, "UPDATE memory_revisions SET source_kind='owner',owner_locked=true WHERE entry_id=$1", legacy)
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content='请锁定：不得改写' WHERE id=$1", mid)
	locked := save("不得改写")
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND NOT owner_locked", ordinary)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND owner_locked", locked)
	up := personalUpkeepToken(f, f.origin)
	f.tool(up, "demote_fact", map[string]any{"topic": "terms", "fact": "不得改写"}, 403)
	f.tool(up, "demote_fact", map[string]any{"topic": "terms", "facts": []string{"历史材料", "异地验收规则"}}, 200)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND retract_reason='demoted'", ordinary)
	paths, err := filepath.Glob(filepath.Join(dir, "memory", "archive-*.md"))
	must(err)
	if len(paths) != 1 {
		t.Fatal("missing archive")
	}
	for _, p := range []string{paths[0], filepath.Join(dir, "memory", "terms.md")} {
		body := memoryContents(t, p)
		if !strings.Contains(body, "异地验收规则") || !strings.Contains(body, "历史材料") || strings.Contains(body, "不得改写") {
			t.Fatal("lossy move")
		}
	}
}

func TestMemoryUpkeepClosedTaskCursor(t *testing.T) {
	f, dir, _ := personalFixture(t)
	cfg := defaultUpkeepScheduleForTest(t)
	count := setupNightlyScheduleFixture(t, f)
	user, bot := f.p.UserID, f.bots[0]
	exec(f.ctx, f.a.db, "UPDATE bots SET last_memory_upkeep_message_at=clock_timestamp() WHERE user_id=$1 AND id=$2", user, bot)
	insert := func(status, title string) string {
		key := id()
		exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,bot_id,session_id,title,status,completion_note,cancel_reason)
      VALUES($1,$2,$3,$4,$5,$6,'验收完毕','计划调整')`, user, key, bot, f.origin, title, status)
		return key
	}
	insert("done", "已结项样本")
	insert("canceled", "取消样本")
	insert("doing", "未结项样本")
	attempt, claim := f.a.claimMemoryUpkeep(f.ctx, cfg, user, bot, nil)
	if claim != upkeepClaimed {
		t.Fatal("new task alone should wake upkeep")
	}
	prompt := attempt.payload["message"].(string)
	for _, needle := range []string{"已结项样本", "取消样本", "验收完毕", "计划调整"} {
		if !strings.Contains(prompt, needle) {
			t.Fatal("missing closure", needle)
		}
	}
	if strings.Contains(prompt, "未结项样本") {
		t.Fatal("leaked active task")
	}
	if !f.a.executeMemoryUpkeep(f.ctx, cfg, attempt) || count.Load() != 1 {
		t.Fatal("no upkeep")
	}
	f.fact("SELECT FROM memory_upkeep_state WHERE user_id=$1 AND bot_id=$2 AND task_seq=$3", user, bot, attempt.taskSeq)
	cfg.now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	if _, claim = f.a.claimMemoryUpkeep(f.ctx, cfg, user, bot, nil); claim != upkeepSkipped {
		t.Fatal("repeated close")
	}
	if _, err := os.Stat(filepath.Join(dir, "memory", "journal")); !os.IsNotExist(err) {
		t.Fatal("unexpected journal")
	}
}

func TestMemoryCommittedCheckpoint(t *testing.T) {
	f, _, _ := personalFixture(t)
	ctx, db := f.ctx, f.a.db
	ref := "fixture-session"
	exec(ctx, db, "UPDATE bot_sessions SET chat_engine='codex',active_turn_engine='codex',active_turn_generation=engine_generation WHERE id=$1", f.origin)
	ack := digest("proof")
	reply := chatModelReply{Text: "OK", MemoryCheckpoint: ack, ExternalSessionID: ref}
	if !f.a.finishForegroundReply(f.p, f.origin, f.turn, foregroundReplyID(f.origin, f.turn), reply, true) {
		t.Fatal("missing reply")
	}
	f.fact("SELECT FROM memory_checkpoints WHERE session_id=$1 AND checkpoint=$2", f.origin, ack)
	f.nextWorkspaceTurn()
	reply.MemoryCheckpoint = digest("lost")
	f.a.finishForegroundReply(f.p, f.origin, f.turn, foregroundReplyID(f.origin, f.turn), reply, false)
	f.fact("SELECT FROM memory_checkpoints WHERE session_id=$1 AND checkpoint=$2", f.origin, ack)
	tx(ctx, db, func(txx *sql.Tx) {
		exec(ctx, txx, `INSERT INTO bot_memory_events(user_id,bot_id,action,summary) SELECT $1,$2,'remember','x' FROM generate_series(1,100)`, f.p.UserID, f.bots[0])
		payload := map[string]any{}
		prepareMemorySync(ctx, txx, f.a.calls[f.sender], 0, payload)
		if payload["memory_sync"].(map[string]any)["gap"] != true {
			t.Fatal("pruned cursor accepted")
		}
	})
}
