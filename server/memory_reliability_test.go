package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const privateHome = "虚构地址海棠路85号"
const privateQuote = "虚构内部报价30451"

func seedPrivateMemory(a *app, user, bot string) {
	dir := filepath.Join(a.root, user, "bots", bot)
	must(os.MkdirAll(filepath.Join(dir, "memory"), 0700))
	must(os.WriteFile(filepath.Join(dir, "memory", "archive-2026-12.md"), []byte(privateQuote), 0600))
	must(os.WriteFile(filepath.Join(dir, "memory", "notes.md"), []byte(privateHome), 0600))
	must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("# Memory\n- 2026-12-12 "+privateHome+" (详见 memory/notes.md)\n"+strings.Repeat("- 2026-12-11 保留在热层\n", 1050)+"- 2026-12-10 超出热层\n"), 0600))
}
func assertExternalMemory(t *testing.T, a *app, payload map[string]any) {
	t.Helper()
	body := string(mustJSON(payload))
	if payload["memory"] != nil && payload["memory"] != "" || payload["memory_audience"] != "external" || payload["external_session_id"] != nil || strings.Contains(body, privateHome) || strings.Contains(body, privateQuote) {
		t.Error("external payload includes private memory or history")
	}
	for _, c := range []struct{ name, args string }{{"list_memory_topics", "{}"}, {"read_memory_topic", `{"topic":"notes"}`}, {"read_memory_topic", `{"topic":"archive-2026-12"}`}} {
		req := httptest.NewRequest("POST", "/internal/tools/"+c.name, strings.NewReader(c.args))
		req.Header.Set("Authorization", "Bearer "+payload["token"].(string))
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != 403 || strings.Contains(w.Body.String(), privateHome) || strings.Contains(w.Body.String(), privateQuote) {
			t.Errorf("%s exposed memory or returned %d", c.name, w.Code)
		}
	}
}
func TestExternalIMMemoryBoundary(t *testing.T) {
	for _, channel := range []string{"feishu", "wechat"} {
		for _, kind := range []string{"group", "p2p"} {
			t.Run(channel+"/"+kind, func(t *testing.T) {
				f := newIMFixture(t)
				configureTestCLI(f.a)
				seedPrivateMemory(f.a, f.p.UserID, f.bot)
				seedPrivateTasks(t, f.a, f.p, f.bot)
				_, session := f.submit(f.external(channel, kind), "公开问题")
				legacy := digest(strings.Join([]string{originIM, session, "", "", ""}, "|"))
				exec(f.ctx, f.a.db, "UPDATE bot_sessions SET external_session_id='previous',external_session_audience=$2 WHERE id=$1", session, legacy)
				exec(f.ctx, f.a.db, "INSERT INTO session_messages(id,session_id,role,content,history_audience) VALUES($1,$2,'assistant',$3,$4)", id(), session, privateHome, legacy)
				runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("pending IM entered runtime") }))
				defer runtime.Close()
				f.a.runtimeURL = runtime.URL
				if f.a.foregroundDispatcher().claim(f.ctx) != nil || !exists(f.ctx, f.a.db, "SELECT FROM connector_inbox WHERE session_id=$1 AND state='waiting' AND reply_text=''", session) {
					t.Fatal("pending IM read private data")
				}
				if exists(f.ctx, f.a.db, "SELECT FROM admissions WHERE scope_json::text LIKE '%'||$1::text||'%'", privateHome) {
					t.Fatal("private history leaked into an admission")
				}
			})
		}
	}

}
func TestOwnerMemoryViewAndCommittedNotice(t *testing.T) {
	f, _, mid := personalFixture(t)
	a, p, bot := f.a, f.p, f.bots[0]
	seedPrivateMemory(a, p.UserID, bot)
	configureTestCLI(a)
	token := personalUpkeepToken(f, f.origin)
	for _, cap := range []string{f.sender, token} {
		f.tool(cap, "read_memory_topic", map[string]any{"topic": "archive-2026-12"}, 404)
		for topic, want := range map[string]string{"notes": privateHome} {
			if got := f.tool(cap, "read_memory_topic", map[string]any{"topic": topic}, 200); got["content"] != nil || got["sections"].([]any)[0].(map[string]any)["body"] != want {
				t.Fatal("private view unavailable", got)
			}
		}
	}
	exec(f.ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','前一轮')", id(), f.origin)
	f.tool(token, "remember_fact", map[string]any{"topic": "notes", "fact": privateHome, "detail": "更新主题正文"}, 200)
	views := make(chan map[string]any, 2)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		must(json.NewDecoder(r.Body).Decode(&payload))
		views <- payload
		ack := ""
		if v, ok := payload["memory_sync"].(map[string]any); ok {
			ack = v["current"].(string)
		}
		jsonOut(w, 200, map[string]string{"text": "已知悉", "external_session_id": "native", "memory_ack": ack})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	_, err := a.chatRun(f.ctx, p, bot, "兼容入口", "full", "")
	must(err)
	target, err := a.currentCloudChatTarget()
	must(err)
	reply, err := a.invokePlainChatModel(f.ctx, p, bot, f.origin, f.turn, mid, "A", "", "普通入口", target, "", nil, false)
	must(err)
	compat, normal := <-views, <-views
	memory := normal["memory"].(string)
	if compat["memory"] != memory || !strings.Contains(memory, privateHome) || strings.Contains(memory, "超出热层") || len(memory) > memoryHotIndexBytes {
		t.Fatal("inconsistent hot view")
	}
	if reply.memoryDelivery == nil || reply.memoryDelivery.current == 0 || normal["memory_sync"] == nil || strings.Contains(normal["message"].(string), "topic=notes") {
		t.Fatal("missing snapshot cursor or redundant notice", normal["message"])
	}
	check := func(want any) {
		t.Helper()
		if !exists(f.ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND memory_seen_seq IS NOT DISTINCT FROM $2", f.origin, want) {
			t.Fatal("unexpected memory cursor", want)
		}
	}
	exec(f.ctx, a.db, "UPDATE bot_sessions SET chat_model=$2,active_turn_engine=chat_engine,active_turn_generation=engine_generation WHERE id=$1", f.origin, target.Model)
	check(nil)
	exec(f.ctx, a.db, `CREATE FUNCTION reject_cursor() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure after reply'; END $$;
 CREATE CONSTRAINT TRIGGER reject_cursor AFTER UPDATE ON bot_sessions DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.memory_seen_seq IS DISTINCT FROM OLD.memory_seen_seq) EXECUTE FUNCTION reject_cursor()`)
	finish := func() bool {
		return a.finishForegroundReply(p, f.origin, f.turn, foregroundReplyID(f.origin, f.turn), reply, true)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected rejected transaction")
			}
		}()
		finish()
	}()
	check(nil)
	if exists(f.ctx, a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND turn_id=$2", f.origin, f.turn) {
		t.Fatal("reply committed without memory cursor")
	}
	exec(f.ctx, a.db, "DROP TRIGGER reject_cursor ON bot_sessions")
	if !finish() {
		t.Fatal("reply lost")
	}
	check(reply.memoryDelivery.current)
}

func TestMemoryWithdrawnIndexAcrossSessions(t *testing.T) {
	for _, change := range []string{"topic", "forget"} {
		t.Run(change, func(t *testing.T) {
			f, dir, _ := personalFixture(t)
			bot := f.bots[0]
			path := filepath.Join(dir, "MEMORY.md")
			const first, second, third = "验收先列风险", "复核保留双栏", "合成分组丙"
			for _, note := range []string{first, second} {
				f.tool(f.sender, "save_memory", map[string]any{"note": note}, 200)
			}
			backup := memoryContents(t, path)
			f.tool(f.sender, "save_memory", map[string]any{"note": third}, 200)
			if change == "forget" {
				backup = memoryContents(t, path)
				f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": third}, 200)
			} else {
				for _, input := range []map[string]any{
					{"op": "add", "topic": "review", "text": "合成样式旧版"},
					{"op": "update", "topic": "review", "old_text": "旧版", "text": "新版"},
				} {
					f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": input}, 200)
				}
			}
			f.fact("SELECT FROM memory_tombstones WHERE user_id=$1 AND bot_id=$2", f.p.UserID, bot)
			f.tool(f.sender, "read_memory_index", nil, 200)

			views := make(chan string, 2)
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Memory string }
				must(json.NewDecoder(r.Body).Decode(&body))
				views <- body.Memory
				jsonOut(w, 200, map[string]string{"text": "核对成功"})
			}))
			defer model.Close()
			f.a.runtimeURL = model.URL
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
			fresh := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, "新会话")
			for _, session := range []string{fresh, f.origin} {
				api := foregroundTestAPI{t, f.a, f.p, bot, session}
				api.send("核对当前约定", "queue", nil, 200)
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='核对成功' AND status='sent'", session)
				view := <-views
				if !strings.Contains(view, first) || !strings.Contains(view, second) || strings.Contains(view, third) != (change == "topic") {
					t.Fatal("hot memory does not reflect current facts")
				}
			}

			f.nextWorkspaceTurn()
			exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input)
				VALUES($1,$2,'user','核对备份',$3,'{"owner_workbench":true}')`, id(), f.origin, f.turn)
			must(os.WriteFile(path, []byte(backup), 0600))
			if got := f.tool(f.sender, "read_memory_index", nil, 409); got["code"] != "MEMORY_SNAPSHOT_CHANGED" {
				t.Fatal("stale backup did not trip the snapshot guard", got)
			}
		})
	}
}

func TestMemoryPublicationAndMissingPointer(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	must(err)
	defer root.Close()
	core := memoryFile{body: "# Memory\n", exists: true}
	must(writeMemoryFile(root, "MEMORY.md", core))
	m := memoryEdit{core: core, idx: parsePersonalIndex(core.body), date: "2026-12-12"}
	m.remember("新的内容", "notes", "正文", false)
	publish := func(want ...string) {
		t.Helper()
		orderMemoryChanges(m.changes)
		if len(want) != len(m.changes) {
			t.Fatal(m.changes)
		}
		for i, c := range m.changes {
			if c.name != want[i] {
				t.Fatalf("step %d got %s", i, c.name)
			}
			must(writeMemoryFile(root, c.name, c.next))
			index := parsePersonalIndex(loadMemoryFile(root, "MEMORY.md", 0).body)
			if strings.Contains(projectHotMemory(root, index), "topic unavailable") {
				t.Fatal("dangling pointer after", c.name)
			}
		}
	}
	publish("memory/notes.md", "MEMORY.md")
	core = loadMemoryFile(root, "MEMORY.md", 0)
	dir := topicDirectory(root, false)
	defer dir.Close()
	m = memoryEdit{core: core, idx: parsePersonalIndex(core.body), topics: dir, date: "2026-12-12", safeArchiveText: func(s string) string { return s }}
	m.forget("", "", "notes", "archive", false)
	publish("memory/archive-2026-12.md", "MEMORY.md", "memory/notes.md")
	if !strings.Contains(projectHotMemory(root, m.idx), "topic unavailable") {
		t.Fatal("missing topic not detected")
	}
}
func TestMemoryCommitAcknowledgementLost(t *testing.T) {
	f, _, _ := personalFixture(t)
	for _, commit := range []bool{true, false} {
		restored := false
		func() {
			defer func() {
				if (recover() == nil) != commit {
					t.Fatal("incorrect commit status")
				}
			}()
			runTransaction(f.ctx, f.a.db, func(tx *sql.Tx) {
				userLock(f.ctx, tx, f.p.UserID)
				onTransactionRollback(tx, func() { restored = true })
				f.a.recordMemoryEvent(f.ctx, tx, f.p.UserID, f.bots[0], f.origin, "upkeep", nil)
			}, func(tx *sql.Tx) error {
				if commit {
					must(tx.Commit())
				} else {
					must(tx.Rollback())
				}
				return errors.New("lost connection")
			})
		}()
		if restored == commit {
			t.Fatal("incorrect file rollback", commit)
		}
	}
}
func TestDaylightPersonalBaseline(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	initial := "# Memory\n- 2026-12-01 周五发布\n"
	must(os.WriteFile(path, []byte(initial), 0600))
	token := personalUpkeepToken(f, f.origin)
	must(os.WriteFile(path, []byte(replaceNodePreference(initial, "desk", "claude")), 0600))
	f.tool(token, "forget_fact", map[string]any{"fact": "周五", "replacement": "误改"}, 200)
	if !strings.Contains(memoryContents(t, path), "周五发布") {
		t.Fatal("partial text unexpectedly changed")
	}
	f.tool(token, "forget_fact", map[string]any{"fact": "周五发布", "replacement": "周六发布"}, 200)
	updated := memoryContents(t, path)
	if !strings.Contains(updated, "周六发布") || !strings.Contains(updated, "desk") {
		t.Fatal(updated)
	}
	importTestIndex(f, path, updated+"\n- 2026-12-02 主人补充\n")
	f.tool(token, "forget_fact", map[string]any{"fact": "周六发布"}, 409)
	f.tool(token, "remember_fact", map[string]any{"fact": "新追加"}, 409)
	f.tool(token, "demote_fact", map[string]any{"fact": "周六发布", "topic": "notes"}, 409)
	final := memoryContents(t, path)
	if !strings.Contains(final, "主人补充") || strings.Contains(final, "新追加") {
		t.Fatal(final)
	}
	exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1", f.p.UserID)
	f.tool(personalUpkeepToken(f, f.origin), "remember_fact", map[string]any{"fact": "新追加"}, 200)
}
