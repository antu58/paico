package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func personalFixture(t *testing.T) (*collaborationFixture, string, string) {
	t.Helper()
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	f := newCollaborationFixture(t)
	mid := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input) VALUES($1,$2,'user','用简体中文',$3,'{"owner_workbench":true}')`, mid, f.origin, f.turn)
	return f, filepath.Join(f.a.root, f.p.UserID, "bots", f.bots[0]), mid
}
func personalUpkeepToken(f *collaborationFixture, source string) string {
	turn, token := id(), id()+id()
	exec(f.ctx, f.a.db, `INSERT INTO bot_memory_upkeep_leases(user_id,bot_id,turn_id,expires_at) VALUES($1,$2,$3,$4)`, f.p.UserID, f.bots[0], turn, f.p.Expires)
	f.a.callsMu.Lock()
	body := memoryContents(f.t, filepath.Join(f.a.root, f.p.UserID, "bots", f.bots[0], "MEMORY.md"))
	f.a.calls[token] = callContext{Actor: f.p, Bot: f.bots[0], Permission: "memory_upkeep", Turn: turn, Until: f.p.Expires, UpkeepGuard: &upkeepMemoryGuard{expectedHash: parsePersonalIndex(body).personalDigest()}, UpkeepBaselineFacts: len(parsePersonalIndex(body).personal)}
	f.a.callsMu.Unlock()
	return token
}
func memoryContents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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

func TestPersonalMemoryFactsAndTopics(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	managed := projectMemoryStart + "- [P-001] 项目简介\n" + projectMemoryEnd + "\n" + nodePreferencePrefix + devicePreferencePrefix + "desk；Agent：claude\n- 2026-01-01 暂不关联的项目位置：" + memoryQuoted("开发目录") + "\n"
	must(os.WriteFile(path, []byte("# Memory\n\n历史普通行\n"+strings.Repeat("其他个人条目\n", 16)+managed), 0600))
	token := personalUpkeepToken(f, f.origin)
	remember := func(fact string, extra map[string]any, status int) map[string]any {
		if extra == nil {
			extra = map[string]any{}
		}
		extra["fact"] = fact
		return f.tool(token, "remember_fact", extra, status)
	}
	forget := func(s string, extra map[string]any, status int) map[string]any {
		if extra == nil {
			extra = map[string]any{}
		}
		extra["fact"] = s
		return f.tool(token, "forget_fact", extra, status)
	}
	remember("- 2000-01-01 使用   Go", nil, 200)
	before := memoryContents(t, path)
	if !strings.Contains(before, "- 2000-01-01 使用 Go") {
		t.Fatal("lost supplied date")
	}
	if remember("使用\ngo", nil, 200)["deduplicated"] != true || memoryContents(t, path) != before {
		t.Fatal("duplicate changed index")
	}
	remember("会议简短", map[string]any{"topic": "meet", "detail": "列明结论"}, 200)
	want := "- " + time.Now().In(memoryZone).Format("2006-01-02") + " 会议简短 (详见 " + testTopicPath(f, "meet") + ")"
	if !strings.HasPrefix(memoryContents(t, path), "# Memory\n"+want+"\n") {
		t.Fatal(memoryContents(t, path))
	}
	if got := f.tool(token, "read_memory_topic", map[string]any{"topic": testTopicPath(f, "meet"), "query": "列明结论"}, 200); !strings.Contains(string(mustJSON(got["sections"])), "列明结论") {
		t.Fatal(got)
	}
	remember("会议简短", map[string]any{"topic": "meet", "detail": "补充议程"}, 200)
	remember("会议简短", map[string]any{"topic": "meet", "detail": "合并后", "replace_topic": true}, 200)
	body := memoryContents(t, filepath.Join(dir, testTopicPath(f, "meet")))
	if strings.Contains(body, "补充议程") || !strings.Contains(body, "合并后") {
		t.Fatal(body)
	}
	archives, err := filepath.Glob(filepath.Join(dir, "memory", "archive-*.md"))
	must(err)
	if len(archives) != 1 || !strings.Contains(memoryContents(t, archives[0]), "补充议程") {
		t.Fatal("previous topic was not archived")
	}
	// Imported duplicates retain their individual dates. A full dated match
	// removes one row, while a partial match still asks for clarification.
	old := memoryContents(t, path) + "- 2020-01-01 重复偏好\n- 2021-01-01 重复偏好\n"
	importTestIndex(f, path, old)
	exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1", f.p.UserID)
	token = personalUpkeepToken(f, f.origin)
	if got := forget("重复偏好", nil, 200); got["matched"] != float64(2) {
		t.Fatal(got)
	}
	forget("- 2020-01-01 重复偏好", nil, 200)
	if got := memoryContents(t, path); strings.Contains(got, "2020-01-01 重复偏好") || !strings.Contains(got, "2021-01-01 重复偏好") {
		t.Fatal(got)
	}
	remember("会议邮件", nil, 200)
	before = memoryContents(t, path)
	if got := forget("会议", nil, 200); got["matched"] != float64(2) || memoryContents(t, path) != before {
		t.Fatal(got)
	}
	if got := forget("不存在的词句", nil, 200); got["matched"] != float64(0) {
		t.Fatal(got)
	}
	for _, s := range []string{"P-001", "skiff:node-preference", "开发目录"} {
		forget(s, nil, 403)
	}
	for _, s := range []string{"bad\x00text", "<!-- skiff:managed -->", f.a.root + "/private.txt", f.a.runtimeSecret, token} {
		remember(s, nil, 400)
		remember("普通事实", map[string]any{"topic": "meet", "detail": s}, 400)
		forget("会议邮件", map[string]any{"replacement": s}, 400)
	}
	remember("普通事实", map[string]any{"detail": "缺少主题"}, 400)
	remember(strings.Repeat("字", 401), nil, 400)
	if memoryContents(t, path) != before {
		t.Fatal("rejected write changed files")
	}
	t.Setenv("MEMORY_TEST_SECRET", "private-fixture-literal")
	remember("引用 private-fixture-literal 完成", nil, 400)
	if memoryContents(t, path) != before {
		t.Fatal("rejected credential changed memory")
	}
	before = memoryContents(t, path)
	forget("- 1999-01-01 使用 go", map[string]any{"replacement": "使用 Rust"}, 200)
	forget("议邮件", nil, 200)
	if memoryContents(t, path) != before {
		t.Fatal("partial or wrong-date match changed memory")
	}
	forget("- 2000-01-01 使用 Go", map[string]any{"replacement": "使用 Rust"}, 200)
	forget("会议邮件", nil, 200)
	forget("历史普通行", nil, 200)
	f.tool(token, "read_memory_topic", map[string]any{"topic": "meet"}, 200)
	forget(want, map[string]any{"topic": "meet", "archive_to": "archive"}, 200)
	if !strings.Contains(memoryContents(t, filepath.Join(dir, "memory", "archive-"+time.Now().In(memoryZone).Format("2006-01")+".md")), "合并后") {
		t.Fatal("archive missing")
	}
	f.tool(token, "read_memory_topic", map[string]any{"topic": "meet"}, 404)
	f.tool(token, "forget_fact", map[string]any{"topic": "archive", "delete_topic": true}, 400)
	if s := memoryContents(t, path); !strings.Contains(s, managed) || !strings.Contains(s, "使用 Rust") || strings.Contains(s, "会议") || strings.Contains(s, "历史普通行") {
		t.Fatal(s)
	}
	base := f.a.cloudStorage(f.ctx, f.a.db, f.p.UserID)
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, base.UsedBytes)
	before = memoryContents(t, path)
	remember("需要更多空间", map[string]any{"topic": "new", "detail": "更多"}, 413)
	if memoryContents(t, path) != before {
		t.Fatal("quota partially applied")
	}
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=NULL WHERE id=$1", f.p.UserID)
	if !exists(f.ctx, f.a.db, "SELECT 1 FROM event_outbox WHERE type='cloud_storage.updated' AND user_id=$1", f.p.UserID) {
		t.Fatal("missing storage event")
	}
	remember("清理成员", map[string]any{"topic": "cleanup", "detail": "note"}, 200)
	f.a.deleteMember(f.ctx, f.p, f.bots[0], nil)
	if _, err := os.Lstat(dir); !os.IsNotExist(err) || exists(f.ctx, f.a.db, "SELECT 1 FROM bot_memory_events WHERE bot_id=$1", f.bots[0]) {
		t.Fatal("member deletion left memory")
	}
}

// Simulate an explicit import; out-of-band edits to a versioned snapshot are rejected.
func importTestIndex(f *collaborationFixture, path, next string) {
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		userLock(f.ctx, t, f.p.UserID)
		(revisionStore{f.ctx, t, f.p.UserID, f.bots[0], f.a}).apply(memoryChange{"MEMORY.md", memoryFile{body: memoryContents(f.t, path)}, memoryFile{body: next}}, "markdown_import", "", false, "")
		must(os.WriteFile(path, []byte(next), 0600))
	})
}
func TestPersonalMemoryLimitsAndProvenance(t *testing.T) {
	f, dir, mid := personalFixture(t)
	token := personalUpkeepToken(f, "")
	path := filepath.Join(dir, "MEMORY.md")
	raw := "# Memory\n" + strings.Repeat("- 2020-01-01 历史\n", memoryHotFactLimit+1)
	writes := map[string]any{"fact": "新事实"}
	for n, fixture := range []string{raw, "# Memory\n" + strings.Repeat("汉", memoryHotIndexBytes/3) + "\n"} {
		writes["fact"] = fmt.Sprintf("新事实%d", n)
		importTestIndex(f, path, fixture)
		exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1", f.p.UserID)
		token = personalUpkeepToken(f, "")
		f.tool(token, "remember_fact", writes, 200)
		if !strings.Contains(memoryContents(t, path), "新事实") {
			t.Fatal("over-target write lost")
		}
	}
	importTestIndex(f, path, "# Memory\n")
	exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1", f.p.UserID)
	token = personalUpkeepToken(f, "")
	denyWrites := func(key string) {
		for _, tool := range []string{"remember_fact", "forget_fact", "demote_fact"} {
			f.tool(key, tool, writes, 403)
		}
		f.tool(key, "save_memory", map[string]any{"note": "新事实"}, 403)
	}
	for _, c := range []callContext{{External: true, IM: true}, {Webhook: webhookTurn{ID: id(), Permission: "analyze_only"}}, {Webhook: webhookTurn{ID: id(), Permission: "auto_dispatch"}}, {Scheduled: true}, {Collaboration: true}, {Permission: "memory_upkeep"}, {Permission: "full"}, {Permission: "read_only"}, {RootOrigin: originWebhook}, {WorkspaceWriteMode: "none"}} {
		c.Actor, c.Session, c.Bot, c.Turn, c.Until = f.p, f.origin, f.bots[0], f.turn, f.p.Expires
		if c.Permission == "" {
			c.Permission = "plain_chat"
		}
		key := id() + id()
		f.a.calls[key] = c
		denyWrites(key)
	}
	// Forgetting the runtime flags does not grant a persisted non-owner input permission.
	for _, src := range []string{`{}`, `{"source":{"kind":"collaboration"}}`, `{"source":{"kind":"forward","channel":"feishu"}}`, `{"source":{"kind":"forward","channel":"wechat"}}`, `{"owner_workbench":true,"source":{"kind":"forward","root_origin":"owner_workbench"}}`} {
		exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=$2 WHERE id=$1", mid, src)
		denyWrites(f.sender)
	}
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input='{"owner_workbench":true}',webhook_origin=true WHERE id=$1`, mid)
	denyWrites(f.sender)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET webhook_origin=false WHERE id=$1`, mid)
	for _, name := range []string{"..", "../x", "/test", "a/b", ".dot", `a\b`, "memory/../file.md"} {
		f.tool(f.sender, "read_memory_topic", map[string]any{"topic": name}, 400)
		f.tool(token, "remember_fact", map[string]any{"fact": "a", "topic": name, "detail": "b"}, 400)
	}
	notes := filepath.Join(dir, "memory")
	f.tool(token, "remember_fact", map[string]any{"fact": "不能超长", "topic": "large", "detail": strings.Repeat("x", memoryTopicBytes)}, 400)
	for i := 0; i < 64; i++ {
		must(os.WriteFile(filepath.Join(notes, fmt.Sprintf("topic%d.md", i)), []byte("note"), 0600))
	}
	f.tool(token, "remember_fact", map[string]any{"fact": "第65篇", "topic": "another", "detail": "note"}, 200)
	exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1", f.p.UserID)
	token = personalUpkeepToken(f, "")
	f.tool(token, "read_memory_topic", map[string]any{"topic": "topic0"}, 200)
	f.tool(token, "forget_fact", map[string]any{"topic": "topic0", "archive_to": "archive"}, 200)
	must(os.MkdirAll(notes, 0700))
	outside := t.TempDir()
	target := filepath.Join(outside, "target.md")
	must(os.WriteFile(target, []byte("untouched"), 0600))
	must(os.Symlink(target, filepath.Join(notes, "test.md")))
	f.tool(f.sender, "read_memory_topic", map[string]any{"topic": "test"}, 400)
	f.tool(token, "remember_fact", map[string]any{"fact": "bad", "topic": "test", "detail": "x"}, 400)
	must(os.RemoveAll(notes))
	must(os.Symlink(outside, notes))
	f.tool(f.sender, "read_memory_topic", map[string]any{"topic": "target"}, 400)
	if memoryContents(t, target) != "untouched" {
		t.Fatal("symlink target modified")
	}
}

func TestSaveMemoryValidationAndDirectWriteBoundary(t *testing.T) {
	f, dir, _ := personalFixture(t)
	a, ctx := f.a, f.ctx
	// A nightly lease must not delay a direct save.
	token := personalUpkeepToken(f, "")
	before := memoryContents(t, filepath.Join(dir, "MEMORY.md"))
	for _, args := range []map[string]any{
		{}, {"note": 123}, {"note": nil}, {"note": ""}, {"note": " \t\n"},
		{"note": strings.Repeat("🙂", 401)}, {"note": "事实", "action": "delete"},
		{"note": "事实", "action": nil}, {"note": "事实", "action": ""},
		{"note": "事实", "topic": nil}, {"note": "事实", "topic": ""},
		{"note": "事实", "topic": "../topic"},
		{"note": "事实", "session_id": f.origin},
	} {
		f.tool(f.sender, "save_memory", args, 400)
	}
	for _, note := range []string{"bad\x00text", "<!-- skiff:managed -->", a.root + "/private.txt", a.runtimeSecret, f.sender} {
		f.tool(f.sender, "save_memory", map[string]any{"note": note}, 400)
	}
	// Foreground direct mutations are forbidden; the sorter has the opposite
	// permission set even with a valid lease.
	f.tool(f.sender, "remember_fact", map[string]any{"fact": "事实"}, 403)
	f.tool(f.sender, "forget_fact", map[string]any{"fact": "事实"}, 403)
	f.tool(token, "save_memory", map[string]any{"note": "事实"}, 403)
	exec(ctx, a.db, "UPDATE users SET memory_upkeep_enabled=false WHERE id=$1", f.p.UserID)
	f.tool(f.sender, "save_memory", map[string]any{"note": "事实"}, 200)
	exec(ctx, a.db, "UPDATE users SET memory_upkeep_enabled=true WHERE id=$1", f.p.UserID)
	t.Setenv("MEMORY_UPKEEP_ENABLED", "false")
	f.tool(f.sender, "save_memory", map[string]any{"note": "事实"}, 200)
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	for _, args := range []map[string]any{
		{"note": strings.Repeat("🙂", 400)},
		{"note": "忘记旧偏好", "action": "forget"},
		{"note": `跨工程 /Users/alice/work ~/demo D:\Projects\demo /api/v1/tasks api_key=环境变量 token 有效期 12 小时`},
	} {
		if got := f.tool(f.sender, "save_memory", args, 200); got["queued"] != false || got["async"] != false || got["summary"] == "" {
			t.Fatal(got)
		}
	}
	if memoryContents(t, filepath.Join(dir, "MEMORY.md")) == before || !exists(ctx, a.db, "SELECT 1 FROM bot_memory_events WHERE bot_id=$1", f.bots[0]) {
		t.Fatal("foreground save did not commit")
	}
}

func TestPersonalMemoryUpkeep(t *testing.T) {
	f, _, mid := personalFixture(t)
	a, ctx, p, bot := f.a, f.ctx, f.p, f.bots[0]
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	t.Setenv("MEMORY_UPKEEP_CHECK_INTERVAL", "15m")
	t.Setenv("MEMORY_UPKEEP_TIMEZONE", "Asia/Shanghai")
	t.Setenv("MEMORY_UPKEEP_HOUR", "3")
	settings := func(method, body string, status int) map[string]any {
		r := httptest.NewRequest(method, "/api/v1/me/memory-upkeep", strings.NewReader(body)).WithContext(context.WithValue(ctx, contextKey{}, p))
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.memoryUpkeepSettings)).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code, w.Body)
		}
		var out map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	if got := settings("GET", "", 200); got["enabled"] != true || got["schedule_mode"] != "nightly" ||
		got["nightly_hour"] != float64(3) || got["timezone"] != "Asia/Shanghai" || got["interval_minutes"] != float64(15) ||
		got["active_bots_eligible"] != float64(len(f.bots)) {
		t.Fatal(got)
	}
	settings("PATCH", `{"enabled":null}`, 400)
	settings("PATCH", `{"enabled":false}`, 200)
	configureTestCLI(a)
	// Platform selection is independent from the Bot's old Claude settings
	// and from the device-side enable switch.
	a.cloudAgentsMu.Lock()
	a.cloudAgents = cloudAgentSnapshot{reachable: true, probes: map[string]protocol.AgentProbeStatus{"agy": {Found: true, Available: true, DefaultModel: "upkeep-model", DefaultThinking: "low"}}}
	a.chatDefaults = platformChatDefaults{Engine: "agy"}
	exec(f.ctx, a.db, "UPDATE bot_sessions SET chat_engine=NULL WHERE user_id=$1", f.p.UserID)
	a.cloudAgentsMu.Unlock()
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		must(json.NewDecoder(r.Body).Decode(&body))
		calls.Add(1)
		if r.URL.Path != "/memory-upkeep" || body["permission"] != "memory_upkeep" || body["turn_id"] == f.turn || body["engine"] != "agy" || body["model"] != "upkeep-model" || body["thinking"] != "low" || body["external_session_id"] != nil {
			t.Error("invalid background path or scope")
		}
		msg := body["message"].(string)
		if !strings.Contains(msg, "Preserve unchanged fields") {
			t.Error("nightly upkeep prompt lacks partial-correction preservation rule")
		}
		if !strings.Contains(msg, "用简体中文") || !strings.Contains(msg, "协作会话直发") || strings.Contains(msg, "EXCLUDED") || strings.Contains(msg, "fixture-sensitive-literal") {
			t.Error("wrong excerpt")
		}
		token := body["token"].(string)
		for _, name := range []string{"dispatch_worker", "send_to_bot", "send_connector_message", "create_schedule", "update_project"} {
			f.tool(token, name, nil, 403)
		}
		f.tool(token, "remember_fact", map[string]any{"fact": "整理偏好", "topic": "preferences", "detail": "用简体中文"}, 200)
		f.tool(token, "forget_fact", map[string]any{"fact": "整理偏好 (详见 " + testTopicPath(f, "preferences") + ")", "replacement": "统一简体中文", "topic": "preferences", "archive_to": "archive"}, 200)
		jsonOut(w, 200, map[string]string{"text": "完成"})
	}))
	defer model.Close()
	a.runtimeURL = model.URL
	t.Setenv("UPKEEP_TEST_SECRET", "fixture-sensitive-literal")
	exec(ctx, a.db, "UPDATE session_messages SET content=content||' fixture-sensitive-literal' WHERE id=$1", mid)
	for _, spec := range []struct {
		src  string
		hook bool
	}{{`{}`, false}, {`{"source":{"kind":"forward"}}`, false}, {`{"owner_workbench":true}`, true}} {
		m := id()
		exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content,webhook_origin,queue_input) VALUES($1,$2,'user','EXCLUDED',$3,$4)", m, f.origin, spec.hook, spec.src)
		exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content,reply_to_message_id) VALUES($1,$2,'assistant','EXCLUDED',$3)", id(), f.origin, m)
	}
	// Even a mistaken positive marker cannot give an external session write authority.
	for _, channel := range []string{"feishu", "wechat", "webhook", "collaboration"} {
		sid, turn := id(), id()
		var source, kind any = nil, channel
		text, status := "EXCLUDED", 403
		if channel == "collaboration" {
			kind, source, text, status = nil, f.bots[1], "协作会话直发", 200
		}
		exec(ctx, a.db, `INSERT INTO bot_sessions(id,user_id,bot_id,source_bot_id,connector_kind,active_turn_id,status)
            VALUES($1,$2,$3,$4,$5,$6,'running')`, sid, p.UserID, bot, source, kind, turn)
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user',$4,'{"owner_workbench":true}')`, id(), sid, turn, text)
		token := f.cap(p, bot, sid, turn)
		for _, tool := range []string{"remember_fact", "forget_fact", "demote_fact"} {
			f.tool(token, tool, map[string]any{"fact": "EXCLUDED"}, 403)
		}
		f.tool(token, "save_memory", map[string]any{"note": text}, status)
	}
	c := memoryUpkeepConfig()
	a.memoryUpkeepCycle(ctx, c)
	if calls.Load() != 0 {
		t.Fatal("disabled runner executed")
	}
	settings("PATCH", `{"enabled":true}`, 200)
	count := func(query string) int { var n int; must(a.db.QueryRow(query).Scan(&n)); return n }
	msgs, notifs := count("SELECT count(*) FROM session_messages"), count("SELECT count(*) FROM user_notifications")
	a.memoryUpkeepCycle(ctx, c)
	if calls.Load() != 0 {
		t.Fatal("nightly upkeep interrupted busy foreground")
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE user_id=$1 AND bot_id=$2", p.UserID, bot)
	a.memoryUpkeepCycle(ctx, c)
	a.memoryUpkeepCycle(ctx, c)
	if calls.Load() != 1 || msgs != count("SELECT count(*) FROM session_messages") || notifs != count("SELECT count(*) FROM user_notifications") {
		t.Fatal("runner repeated or wrote to foreground")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND unread_count=0", f.origin) || !exists(ctx, a.db, "SELECT 1 FROM bots WHERE id=$1 AND last_memory_upkeep_at IS NOT NULL AND last_memory_upkeep_message_at IS NOT NULL", bot) {
		t.Fatal("foreground lease or watermark incorrect")
	}
	if count("SELECT count(*) FROM bot_memory_events WHERE action='upkeep'") != 2 {
		t.Fatal("missing upkeep delta")
	}
	// Elapsed cooldown alone is insufficient. The processed input is consumed.
	exec(ctx, a.db, "UPDATE bots SET last_memory_upkeep_at=now()-interval '1 day' WHERE id=$1", bot)
	a.memoryUpkeepCycle(ctx, c)
	if calls.Load() != 1 {
		t.Fatal("reprocessed input")
	}
}

func TestMemoryEventRetentionAndConcurrentCallback(t *testing.T) {
	f, dir, _ := personalFixture(t)
	token := personalUpkeepToken(f, f.origin)
	a, ctx, bot := f.a, f.ctx, f.bots[0]
	other := a.createChatSession(ctx, a.db, f.p, bot, "previous")
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','already visited')", id(), other)
	for i := 0; i < 100; i++ {
		exec(ctx, a.db, "INSERT INTO bot_memory_events(user_id,bot_id,action) VALUES($1,$2,'remember')", f.p.UserID, bot)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			f.tool(token, "remember_fact", map[string]any{"fact": fmt.Sprintf("并发偏好%d", i)}, 200)
		}(i)
	}
	wg.Wait()
	if strings.Count(memoryContents(t, filepath.Join(dir, "MEMORY.md")), "并发偏好") != 8 {
		t.Fatal("lost concurrent fact")
	}
	var count int
	must(a.db.QueryRow("SELECT count(*) FROM bot_memory_events WHERE bot_id=$1", bot).Scan(&count))
	if count != 100 {
		t.Fatal(count)
	}
	call := a.calls[f.sender]
	payload := map[string]any{}
	exec(ctx, a.db, "UPDATE bot_sessions SET memory_seen_seq=0,external_session_id='native' WHERE id=$1", call.Session)
	payload["external_session_id"] = "native"
	d := a.prepareMemorySync(ctx, a.db, call, cloudChatTarget{}, payload, false)
	if d.current == 0 || payload["memory"] == nil {
		t.Fatal("missing retained-event gap")
	}
	fresh := a.createChatSession(ctx, a.db, f.p, bot, "fresh")
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND memory_seen_seq IS NULL", fresh)
}

func TestMemoryPressureLeaseAndFailureBackoff(t *testing.T) {
	f, dir, mid := personalFixture(t)
	a, ctx, bot := f.a, f.ctx, f.bots[0]
	exec(ctx, a.db, "DELETE FROM session_messages WHERE id=$1", mid)
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("# Memory\n"+strings.Repeat("老约定\n", memoryHotFactLimit)), 0600))
	configureTestCLI(a)
	config := memoryUpkeepConfig()
	start, release := make(chan struct{}, 1), make(chan struct{})
	var count atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			start <- struct{}{}
			<-release
		}
		w.WriteHeader(503)
	}))
	defer model.Close()
	a.runtimeURL = model.URL
	done := make(chan struct{})
	go func() { defer close(done); a.upkeepMember(ctx, config, f.p.UserID, bot) }()
	select {
	case <-start:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("pressure did not trigger upkeep")
	}
	a.upkeepMember(ctx, config, f.p.UserID, bot)
	close(release)
	<-done
	a.upkeepMember(ctx, config, f.p.UserID, bot)
	if count.Load() != 1 || !exists(ctx, a.db, "SELECT 1 FROM bot_memory_upkeep_leases WHERE bot_id=$1 AND expires_at>clock_timestamp() AND turn_id=''", bot) {
		t.Fatal("duplicate inference or no backoff")
	}
	if exists(ctx, a.db, "SELECT 1 FROM bots WHERE id=$1 AND last_memory_upkeep_at IS NOT NULL", bot) || exists(ctx, a.db, "SELECT 1 FROM bot_memory_events WHERE bot_id=$1", bot) {
		t.Fatal("failed inference advanced watermark or generated events")
	}
}

func TestEngineeringMemoryTextAndUpkeep(t *testing.T) {
	f, dir, _ := personalFixture(t)
	token := personalUpkeepToken(f, "")
	facts := []string{
		"Mac 项目 /Users/alice/工程 ~/work/another",
		`Windows 项目 D:\Projects\工程，Linux /home/alice/work`,
		"项目说明 file:///Users/alice/工程 README 对应 /api/v1/tasks 和 /skiff/operations/",
		"登录 token 有效期 12 小时；api_key=环境变量；config=开发环境；password 由用户授权",
	}
	for _, fact := range facts {
		if got := f.a.upkeepText(fact); got != fact {
			t.Fatalf("upkeep changed engineering text: %q", got)
		}
		f.tool(token, "remember_fact", map[string]any{"fact": fact, "topic": "engineering", "detail": fact}, 200)
		if got := memoryContents(t, filepath.Join(dir, "MEMORY.md")); !strings.Contains(got, fact) {
			t.Fatalf("core lost fact %q: %s", fact, got)
		}
		if got := f.tool(token, "read_memory_topic", map[string]any{"topic": "engineering", "query": fact}, 200); !strings.Contains(got["sections"].([]any)[0].(map[string]any)["body"].(string), fact) {
			t.Fatal(got)
		}
	}
	for _, bad := range []string{f.a.runtimeSecret, f.a.root + "/private", "<!-- skiff:", "\x00"} {
		if strings.Contains(f.a.upkeepText("前 "+bad+" 后"), bad) {
			t.Fatalf("upkeep did not scrub platform value: %q", bad)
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
