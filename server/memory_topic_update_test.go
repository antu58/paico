package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFoundationMemoryRevisionCAS(t *testing.T) {
	f, dir, _ := personalFixture(t)
	ctx, a := f.ctx, f.a
	t.Setenv("MEMORY_UPKEEP_ENABLED", "false")
	exec(ctx, a.db, "UPDATE users SET memory_upkeep_enabled=false WHERE id=$1", f.p.UserID)
	const first = "## 一\n"
	const last = "## 三\n原样保留\n"
	const topic = "handover"
	path := filepath.Join(dir, "memory", topic+".md")
	must(os.MkdirAll(filepath.Dir(path), 0700))
	head := first + strings.Repeat("甲", 1100) + "\n"
	must(os.WriteFile(path, []byte(head+"## 二\n旧值-39\n"+last), 0600))
	read := func() map[string]any {
		return f.tool(f.sender, "read_memory_topic", map[string]any{"topic": topic}, 200)
	}
	parts := read()["sections"].([]any)
	middle := parts[1].(map[string]any)
	f.tool(f.sender, "save_memory", map[string]any{"action": "update", "topic": topic, "note": "禁止覆盖"}, 409)
	update := map[string]any{"action": "update", "note": "唯一更正-39" + strings.Repeat("长", 800), "section_id": middle["section_id"], "expected_revision": 1}
	got := f.tool(f.sender, "save_memory", update, 200)
	if got["saved"] != true {
		t.Fatal("update failed")
	}
	if read()["content"] != head+"## 二\n"+update["note"].(string)+"\n"+last {
		t.Fatal("neighbour section changed")
	}
	update["note"] = "竞争写入"
	if f.tool(f.sender, "save_memory", update, 409)["current_revision"] != float64(2) {
		t.Fatal("no CAS conflict")
	}
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "topic": topic, "note": "撤回", "entry_id": middle["entry_id"], "expected_revision": 2}, 200)
	if read()["content"] != head+last || memoryContents(t, path) != head+last {
		t.Fatal("withdrawal diverged")
	}
	f.fact(`SELECT FROM memory_revisions WHERE entry_id=$1 AND status='retracted' AND revision=2`, middle["entry_id"])
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM bot_memory_events WHERE bot_id=$1 AND (summary LIKE '%唯一更正%' OR summary LIKE '%旧值%'))`, f.bots[0])
	f.fact(`SELECT FROM bot_memory_events WHERE bot_id=$1 AND summary LIKE '%retracted%'`, f.bots[0])
	f.tool(f.sender, "save_memory", map[string]any{"note": "撤回示例"}, 200)
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": "撤回示例"}, 200)
	if rows := f.tool(f.sender, "read_memory_index", map[string]any{"scope": "all_current", "query": "撤回示例"}, 200)["entries"].([]any); len(rows) != 0 {
		t.Fatal("withdrawn value recalled")
	}
}

func TestFoundationMemoryBeyondHotView(t *testing.T) {
	f, dir, _ := personalFixture(t)
	core := "# Memory\n- 主人核心约定\n" + strings.Repeat("- 示例\n", 149) + "- 第151条可达\n" + projectMemoryStart + strings.Repeat("项目资料", 20000) + "\n" + projectMemoryEnd
	must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(core), 0600))
	hot := parsePersonalIndex(core).hotView()
	if !strings.Contains(hot, "主人核心约定") || strings.Contains(hot, "第151条可达") || len(hot) > 48<<10 {
		t.Fatal("incorrect budget")
	}
	result := f.tool(f.sender, "use_action", map[string]any{"action": "memory.index", "input": map[string]any{"scope": "all_current", "query": "第151条"}}, 200)
	if len(result["entries"].([]any)) != 1 {
		t.Fatal("cold fact not accessible")
	}
	page := f.tool(f.sender, "read_memory_index", map[string]any{"scope": "all_current", "query": "示例"}, 200)
	rows := page["entries"].([]any)
	if len(rows) != 20 || page["next_offset"] != float64(20) {
		t.Fatal("current facts not paginated")
	}
	first, second := rows[0].(map[string]any)["entry_id"], rows[1].(map[string]any)["entry_id"]
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": "撤回", "entry_id": second, "expected_revision": 1}, 200)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND status='retracted'", second)
	f.fact("SELECT FROM memory_revisions WHERE entry_id=$1 AND status='current' AND revision=1", first)
}
