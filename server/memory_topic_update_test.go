package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTopicUpdateCommitsCurrentIndexAndArchive(t *testing.T) {
	f, dir, _ := personalFixture(t)
	const topic = "handover"
	const old = "第一章 来源\n第二章 开班\n第三章 旧栗17 留17天\n第四章 交班"
	next := strings.Replace(old, "旧栗17 留17天", "新榕09 留9天", 1)
	must(os.MkdirAll(filepath.Join(dir, "memory"), 0700))
	path := filepath.Join(dir, "memory", topic+".md")
	must(os.WriteFile(path, []byte(old), 0600))
	save := func(note string) string {
		return f.tool(f.sender, "save_memory", map[string]any{"action": "update", "topic": topic, "note": note}, 200)["save_id"].(string)
	}
	key := save("第三章  新榕09 留9天。")
	for _, s := range []string{"第三章 新榕09 留9天", "  第三章\n新榕09 留9天 ！;；. "} {
		if save(s) != key {
			t.Fatal("duplicate save")
		}
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Token string }
		must(json.NewDecoder(r.Body).Decode(&b))
		for _, flag := range []string{"delete_topic", "archive_to"} {
			arg := map[string]any{"save_id": key, "topic": topic, flag: true}
			if flag == "archive_to" {
				arg[flag] = "archive"
			}
			f.tool(b.Token, "forget_fact", arg, 400)
		}
		f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='processing'", key)
		f.tool(b.Token, "remember_fact", map[string]any{"save_id": key, "fact": "交班规程", "topic": topic, "replace_topic": true, "detail": next}, 200)
		jsonOut(w, 200, map[string]string{"text": "完成"})
	}))
	defer model.Close()
	f.a.runtimeURL = model.URL
	if !f.a.runMemorySaveBatch(f.ctx) {
		t.Fatal("not claimed")
	}
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='saved'", key)
	if !strings.Contains(memoryContents(t, path), next) || !strings.Contains(memoryContents(t, filepath.Join(dir, "MEMORY.md")), topicPath(topic)) {
		t.Fatal("missing current version")
	}
	archives, err := filepath.Glob(filepath.Join(dir, "memory", "archive-*.md"))
	must(err)
	if len(archives) != 1 || !strings.Contains(memoryContents(t, archives[0]), old) {
		t.Fatal("archive missing")
	}
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "核实专题")
	turn := id()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user','规程？','{"owner_workbench":true}')`, id(), session, turn)
	got := f.tool(f.cap(f.p, f.bots[0], session, turn), "read_memory_topic", map[string]any{"topic": topic}, 200)
	if !strings.Contains(got["content"].(string), next) {
		t.Fatal("new session could not read current topic")
	}
	if save("第三章 新榕09 留19天。") == key {
		t.Fatal("merged distinct values")
	}
}
