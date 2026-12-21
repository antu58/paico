package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoryChangeProvenance(t *testing.T) {
	f, _, _ := personalFixture(t)
	ctx, user, bot := f.ctx, f.p.UserID, f.bots[0]
	api := foregroundTestAPI{t, f.a, f.p, bot, f.origin}
	check := func(source string) string {
		t.Helper()
		got := api.call(f.a.memory, "GET", bot, "", "", 200)["memory_change"]
		var row map[string]any
		must(json.Unmarshal(one(ctx, f.a.db, botSelect+" AND x.id=$2", user, bot), &row))
		if string(mustJSON(row["memory_change"])) != string(mustJSON(got)) {
			t.Fatal("read and list disagree")
		}
		if got == nil && source == "" {
			return ""
		}
		change, ok := got.(map[string]any)
		if !ok || change["source"] != source || len(change) != 2 {
			t.Fatal("wrong personal change", got)
		}
		at := change["at"].(string)
		_, err := time.Parse(time.RFC3339Nano, at)
		must(err)
		return at
	}
	device := func(node string) {
		tx(ctx, f.a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			f.a.writeNodePreference(ctx, t, user, bot, node, "codex")
		})
		f.fact("SELECT FROM bot_memory_events WHERE bot_id=$1 AND action<>'upkeep' AND change_refs->>'source'='device'", bot)
	}
	device("one")
	check("")
	tx(ctx, f.a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		f.a.rememberSkippedProjectLocation(ctx, t, user, bot, f.origin, "fixture")
	})
	check("")
	f.tool(f.sender, "save_memory", map[string]any{"note": "偏好图表"}, 200)
	chat := check("chat")
	device("two")
	exec(ctx, f.a.db, "UPDATE bot_memory_events SET action='upkeep',change_refs=change_refs-'source' WHERE bot_id=$1 AND change_refs->>'source'='device'", bot)
	if check("chat") != chat {
		t.Fatal("legacy device preference moved timestamp")
	}
	token := personalUpkeepToken(f, f.origin)
	f.tool(token, "remember_fact", map[string]any{"fact": "偏好表格"}, 200)
	check("upkeep")
	exec(ctx, f.a.db, "UPDATE bot_memory_events SET change_refs=change_refs-'source' WHERE bot_id=$1", bot)
	legacy := check("upkeep")
	exec(ctx, f.a.db, "INSERT INTO bot_memory_events(user_id,bot_id,action) VALUES($1,$2,'upkeep')", user, bot)
	if check("upkeep") != legacy {
		t.Fatal("legacy preference obscured personal revision")
	}
	token = personalUpkeepToken(f, f.origin)
	f.tool(token, "forget_fact", map[string]any{"fact": "偏好表格"}, 200)
	withdrawn := check("upkeep")
	device("three")
	if check("upkeep") != withdrawn {
		t.Fatal("device preference moved timestamp")
	}
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": "偏好图表"}, 200)
	check("chat")
}

func TestFlatMemoryProjectionAndCAS(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	call := func(input map[string]any, status int) map[string]any {
		t.Helper()
		return f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": input}, status)
	}
	find := func(id any) []any { return call(map[string]any{"op": "find", "id": id}, 200)["entries"].([]any) }
	note := "发布核对\n" + strings.Repeat("甲", 3992) + "原记录"
	saved := call(map[string]any{"op": "add", "text": note}, 200)
	key := saved["id"]
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	read := func() []any {
		return api.call(func(w http.ResponseWriter, r *http.Request) {
			r.URL.RawQuery = "entry_id=" + key.(string)
			f.a.memory(w, r)
		}, "GET", api.bot, "", "", 200)["entries"].([]any)
	}
	if read()[0].(map[string]any)["body"] != note {
		t.Fatal("owner read lost content")
	}
	page := memoryContents(t, path)
	if !strings.Contains(page, "发布核对 [id="+key.(string)+"]") || strings.Contains(page, "原记录") || strings.Contains(page, "memory/") {
		t.Fatal(page)
	}
	if _, err := os.Stat(filepath.Join(dir, "memory")); !os.IsNotExist(err) {
		t.Fatal("created extra files")
	}
	if got := find(key)[0].(map[string]any); got["body"] != note || got["revision"] != float64(1) {
		t.Fatal("full text lost")
	}
	call(map[string]any{"op": "add", "text": note + "长"}, 400)
	call(map[string]any{"op": "update", "text": "竞态", "id": key}, 400)
	next := strings.Replace(note, "原记录", "新记录", 1)
	update := map[string]any{"op": "update", "id": key, "rev": 1, "text": next}
	if got := call(update, 200); got["id"] != key || got["rev"] != float64(2) {
		t.Fatal(got)
	}
	update["text"] = "过期"
	if got := call(update, 409); got["current_revision"] != float64(2) {
		t.Fatal(got)
	}
	if find(key)[0].(map[string]any)["body"] != next {
		t.Fatal("lost update")
	}
	for n := range 26 {
		call(map[string]any{"op": "add", "text": fmt.Sprintf("%d %s", n, strings.Repeat("界", 390))}, 200)
	}
	page = memoryContents(t, path)
	if len(page) > memoryHotIndexBytes || strings.Contains(page, "发布核对") {
		t.Fatal("invalid hot budget")
	}
	rows := call(map[string]any{"op": "find", "query": "新记录"}, 200)["entries"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["entry_id"] != key || find(key)[0].(map[string]any)["body"] != next {
		t.Fatal("cold note unreachable")
	}
	call(map[string]any{"op": "forget", "id": key}, 200)
	if len(find(key)) != 0 || len(read()) != 0 {
		t.Fatal("withdrawn entry returned")
	}
	f.tool(personalUpkeepToken(f, ""), "remember_fact", map[string]any{"fact": next}, 409)
}

func TestMemoryReplacementSnapshot(t *testing.T) {
	f, dir, _ := personalFixture(t)
	bot := f.bots[0]
	api := foregroundTestAPI{t, f.a, f.p, bot, f.origin}
	path := filepath.Join(dir, "MEMORY.md")
	put := func(old, next string, status int) string {
		t.Helper()
		must(os.WriteFile(path, []byte(old), 0600))
		v := api.call(f.a.memory, "PUT", bot, string(mustJSON(map[string]any{"confirm": true, "content_hash": digest(old), "content": next})), "", status)
		if status == 409 && memoryContents(t, path) != old {
			t.Fatal("conflict wrote disk")
		}
		return fmt.Sprint(v["content"])
	}
	raw := "# Memory\n甲\n乙\n"
	page := put(raw, raw, 200)
	if !strings.Contains(page, "- 甲\n- 乙") {
		t.Fatal(page)
	}
	for _, old := range []string{"# Memory\n- 丙\n- 乙\n", "# Memory\n- 乙\n- 甲\n"} {
		put(old, strings.Replace(old, "Memory", "Title", 1), 409)
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_tombstones)")
	must(os.WriteFile(path, []byte(page), 0600))
	save := func(note string) string {
		return f.tool(f.sender, "save_memory", map[string]any{"note": note}, 200)["id"].(string)
	}
	for i := range 24 {
		save(fmt.Sprintf("%02d %s", i, strings.Repeat("字", 390)))
	}
	long := save("长记忆\n" + strings.Repeat("字", 430))
	page = memoryContents(t, path)
	if strings.Contains(page, "甲") || !strings.Contains(page, long) {
		t.Fatal("expected cold row and summary")
	}
	put(page, strings.Replace(page, "长记忆", "短记忆", 1), 409)
	put(page, strings.Replace(page, "Memory", "Title", 1), 200)
	f.fact("SELECT FROM memory_revisions WHERE status='current' AND (entry_id=$1 OR body='甲') HAVING count(*)=2", long)
}

func TestMemoryNormalization(t *testing.T) {
	f, _, _ := personalFixture(t)
	for _, note := range []string{"-\n2025-12-31 \n\t周一\n核对", "周一 核对"} {
		f.tool(f.sender, "save_memory", map[string]any{"note": note}, 200)
	}
	f.fact("SELECT FROM memory_revisions WHERE status='current' HAVING count(*)=1")
	f.tool(f.sender, "save_memory", map[string]any{"note": "2026-12-01 暂不关联的项目位置：工作区"}, 400)
}

func TestMemoryBusinessDates(t *testing.T) {
	f, _, mid := personalFixture(t)
	const first, second = "2026-12-20 现场验收", "2026-12-21 现场验收"
	save := func(note string) any { return f.tool(f.sender, "save_memory", map[string]any{"note": note}, 200)["id"] }
	a := save(first)
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, "请锁定："+second)
	b := save(second)
	if a == b || save(second) != b {
		t.Fatal("business dates merged or duplicate added")
	}
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND body=$2 AND NOT owner_locked AND revision=1", a, first)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND body=$2 AND owner_locked AND revision=1", b, second)
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "entry_id": a}, 200)
	f.tool(f.sender, "save_memory", map[string]any{"action": "update", "entry_id": b, "expected_revision": 1, "note": second + " 下午"}, 200)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND status='current' AND owner_locked AND revision=2", b)
	up := personalUpkeepToken(f, "")
	for _, v := range []string{first, memoryLine(first), "- 2026-12-18 " + first} {
		f.tool(up, "remember_fact", map[string]any{"fact": v}, 409)
	}
	save("2026-12-22 现场验收")
	save("运行日志 [id=42]")
	save("日志 [id=" + id() + "] 处理完成")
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
	f.tool(up, "remember_fact", map[string]any{"fact": "### " + fact + "\n注释"}, 409)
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
		f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "entry_id": r.(map[string]any)["entry_id"], "expected_revision": 1}, 200)
	}
	f.tool(f.sender, "read_memory_index", nil, 200)
	must(os.WriteFile(path, []byte(old), 0600))
	f.tool(f.sender, "read_memory_index", nil, 409)
}

func TestMemoryOwnerLocksStayFirstAndProtected(t *testing.T) {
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
	f.tool(up, "forget_fact", map[string]any{"fact": "不得改写"}, 403)
	f.tool(up, "remember_fact", map[string]any{"fact": "最新普通资料"}, 200)
	page := memoryContents(t, filepath.Join(dir, "MEMORY.md"))
	if strings.Index(page, "不得改写") > strings.Index(page, "最新普通资料") {
		t.Fatal(page)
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

func TestMemoryRenderedWithdrawal(t *testing.T) {
	f, dir, _ := personalFixture(t)
	const fact = "每周复核"
	key := f.tool(f.sender, "save_memory", map[string]any{"note": "## 2026-01-02\n\n" + fact}, 200)["id"]
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "entry_id": key}, 200)
	up := personalUpkeepToken(f, "")
	for _, text := range []string{fact, "- ## 2026-01-02  " + fact, "- ### " + fact} {
		f.tool(up, "remember_fact", map[string]any{"fact": text}, 409)
		f.tool(f.sender, "save_memory", map[string]any{"note": text}, 409)
	}
	for _, text := range []string{fact + " (详见 memory/t-demo.md)", fact + " (see memory/old.md)", fact + " [id=" + id() + "]"} {
		f.tool(up, "remember_fact", map[string]any{"fact": text}, 400)
		f.tool(f.sender, "save_memory", map[string]any{"note": text}, 400)
	}
	f.fact("SELECT FROM memory_tombstones WHERE entry_id=$1 AND fingerprint IN(SELECT memory_keys($2))", key, "- ### "+fact+" (详见 memory/t-demo.md)")
	old := memoryContents(t, filepath.Join(dir, "MEMORY.md"))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.call(f.a.memory, "PUT", f.bots[0], string(mustJSON(map[string]any{"confirm": true, "content_hash": digest(old), "content": old + "\n# " + fact})), "", 409)
	if strings.Contains(f.a.hotPage(f.ctx, f.a.db, f.a.calls[f.sender]), fact) {
		t.Fatal("title revived fact")
	}
}

func TestMemoryLegacyEdits(t *testing.T) {
	f, _, mid := personalFixture(t)
	body := "\n## 2026-01-02\n\n" + strings.Repeat("甲", 4500) + "初\n"
	entry := id()
	exec(f.ctx, f.a.db, "INSERT INTO memory_revisions(user_id,bot_id,entry_id,revision,body,source_kind,status) VALUES($1,$2,$3,1,$4,'owner','current')", f.p.UserID, f.bots[0], entry, body)
	edit := func(text string, rev int, status int) map[string]any {
		return f.tool(f.sender, "save_memory", map[string]any{"action": "update", "entry_id": entry, "expected_revision": rev, "note": text}, status)
	}
	edit(body+"新", 1, 400)
	next := strings.Replace(body, "初", "终", 1)
	edit(next, 1, 200)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND revision=2 AND body=$2", entry, next)
	c := f.a.calls[f.sender]
	c.SourceMessageID, c.sourceGuard = mid, &sourceGuard{}
	f.a.calls[f.sender] = c
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content='请改为新的短文' WHERE id=$1", mid)
	if edit("新的短文", 1, 409)["current_revision"] != float64(2) || len(c.sourceGuard.pending) != 0 {
		t.Fatal("queued stale version")
	}
	if edit("新的短文", 2, 200)["status"] != "pending" {
		t.Fatal("expected guarded update")
	}
	if f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": strings.TrimSpace(next)}, 200)["status"] != "saved" {
		t.Fatal("old note did not match")
	}
	f.a.finishSourceGuard(f.ctx, c, f.sender, true)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_revisions WHERE entry_id=$1 AND status='current')", entry)
}

func TestDeferredMemoryCAS(t *testing.T) {
	f, _, mid := personalFixture(t)
	entry := f.tool(f.sender, "save_memory", map[string]any{"note": "待改旧文"}, 200)["id"]
	c := f.a.calls[f.sender]
	c.SourceMessageID, c.sourceGuard = mid, &sourceGuard{}
	f.a.calls[f.sender] = c
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content='改为新版甲或新版乙' WHERE id=$1", mid)
	for _, v := range []string{"新版甲", "新版甲", "新版乙"} {
		if f.tool(f.sender, "save_memory", map[string]any{"action": "update", "entry_id": entry, "expected_revision": 1, "note": v}, 200)["status"] != "pending" {
			t.Fatal("early publication")
		}
	}
	f.a.finishSourceGuard(f.ctx, c, f.sender, true)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND revision=2 AND body='新版甲' AND status='current'", entry)
	f.fact("SELECT FROM bot_memory_save_requests WHERE action='update' AND status='saved' HAVING count(*)=1")
}
