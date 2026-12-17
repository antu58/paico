package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMemoryVersionsColdSilentDeltaAndGap(t *testing.T) {
	f, dir, _ := personalFixture(t)
	ctx, a, bot := f.ctx, f.a, f.bots[0]
	c := f.a.calls[f.sender]
	path := filepath.Join(dir, "MEMORY.md")
	must(os.WriteFile(path, []byte("# Memory\n- 初始约定\n"), 0600))
	exec(ctx, a.db, "UPDATE bot_sessions SET external_session_id='thread',chat_model='alpha' WHERE id=$1", f.origin)
	target := cloudChatTarget{Model: "alpha"}
	project := func(force bool) (map[string]any, *memoryDelivery) {
		payload := map[string]any{"external_session_id": "thread"}
		var d *memoryDelivery
		tx(ctx, a.db, func(q *sql.Tx) {
			userLock(ctx, q, f.p.UserID)
			d = a.prepareMemorySync(ctx, q, c, target, payload, force)
		})
		return payload, d
	}
	ack := func(d *memoryDelivery, version string) {
		tx(ctx, a.db, func(q *sql.Tx) {
			d.confirm(ctx, q, f.origin, f.turn, chatModelReply{MemoryAck: version, Text: "ok", ExternalSessionID: "thread"})
		})
	}
	first, d := project(false)
	if d.seen != nil || d.current != 0 || !strings.Contains(first["memory"].(string), "初始约定") {
		t.Fatal("zero-event cold page was skipped")
	}
	ack(d, "1")
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND memory_seen_seq IS NULL", f.origin)
	ack(d, "0")
	for range 19 {
		p, _ := project(false)
		if _, ok := p["memory"]; ok || p["memory_delta"] != nil {
			t.Fatal("unchanged page transmitted")
		}
	}
	if p, _ := project(true); p["memory"] != first["memory"] {
		t.Fatal("lost runtime context not restored")
	}
	store := func(note string) { f.tool(f.sender, "save_memory", map[string]any{"note": note}, 200) }
	store("临时偏好")
	exec(ctx, a.db, `INSERT INTO bot_memory_events(user_id,bot_id,action) VALUES($1,$2,'remember')`, f.p.UserID, f.bots[1])
	store("另一条新事实")
	f.tool(f.sender, "save_memory", map[string]any{"action": "update", "previous": "临时偏好", "note": "最终偏好"}, 200)
	p, next := project(false)
	if p["memory"] != nil || strings.Contains(string(mustJSON(p)), "临时偏好") {
		t.Fatal("replayed an intermediate value")
	}
	apply := func(page string, delta any) string {
		lines := strings.Split(page, "\n")
		for _, change := range slices.Backward(delta.([]memoryDelta)) {
			lines = slices.Replace(lines, change.At, change.At+change.Remove, change.Lines...)
		}
		return strings.Join(lines, "\n")
	}
	page := apply(first["memory"].(string), p["memory_delta"])
	if page != parsePersonalIndex(memoryContents(t, path)).hotView() || !strings.Contains(page, "最终偏好") {
		t.Fatal("delta missed visible changes")
	}
	// A concurrent withdrawal cannot be acknowledged by the earlier response.
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": "最终偏好"}, 200)
	ack(next, fmt.Sprint(next.current))
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND memory_seen_seq=$2 AND external_session_id='thread' AND engine_generation=0", f.origin, next.current)
	p, removed := project(false)
	if strings.Contains(string(mustJSON(p)), "最终偏好") || apply(page, p["memory_delta"]) != parsePersonalIndex(memoryContents(t, path)).hotView() {
		t.Fatal("withdrawal patch leaked or missed the old line")
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_model='beta' WHERE id=$1", f.origin)
	ack(removed, fmt.Sprint(removed.current))
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND memory_seen_seq=$2", f.origin, next.current)
	exec(ctx, a.db, `DELETE FROM bot_memory_events WHERE bot_id=$1 AND id=$2`, bot, next.current)
	if p, _ := project(false); p["memory"] == nil {
		t.Fatal("lost anchor requires cold page")
	}
}

func TestMemoryOpenSessionSeesWithdrawalWithoutRotation(t *testing.T) {
	f, _, _ := personalFixture(t)
	configureTestCLI(f.a)
	bot := f.bots[0]
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, "并行会话")
	api := foregroundTestAPI{t, f.a, f.p, bot, other}
	const note = "仅保留到周三的约定"
	f.tool(f.sender, "save_memory", map[string]any{"note": note}, 200)
	messages := make(chan map[string]any, 4)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		must(json.NewDecoder(r.Body).Decode(&p))
		messages <- p
		if p["message"] == "恢复只读快照" && p["memory"] == nil {
			jsonOut(w, 200, map[string]bool{"memory_need_full": true})
			return
		}
		jsonOut(w, 200, map[string]any{"text": "收到", "external_session_id": "native-session", "memory_ack": p["memory_sync"].(map[string]any)["current"]})
	}))
	defer model.Close()
	f.a.runtimeURL = model.URL
	api.send("核对", "queue", nil, 200)
	first := <-messages
	if !strings.Contains(first["memory"].(string), note) {
		t.Fatal("new session missed existing entry")
	}
	for n := range 19 {
		api.send(fmt.Sprintf("续聊 %d", n), "queue", nil, 200)
		p := <-messages
		if p["memory"] != nil || p["memory_delta"] != nil || p["external_session_id"] != "native-session" {
			t.Fatal("unexpected page on same version", n)
		}
	}
	f.tool(f.sender, "save_memory", map[string]any{"action": "forget", "note": note}, 200)
	api.send("核对最新约定", "queue", nil, 200)
	removed := <-messages
	if removed["memory_delta"] == nil || removed["session_key"] != first["session_key"] || removed["external_session_id"] != "native-session" || strings.Contains(string(mustJSON(removed)), note) {
		t.Fatal("withdrawal leaked old content or rotated native context")
	}
	api.send("恢复只读快照", "queue", nil, 200)
	warm := <-messages
	if len(messages) != 1 {
		t.Fatal("missing single pre-launch retry")
	}
	cold := <-messages
	if warm["memory"] != nil || cold["memory"] == nil || warm["turn_id"] != cold["turn_id"] || strings.Contains(cold["memory"].(string), note) {
		t.Fatal("bad cold retry")
	}
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND engine_generation=0 AND memory_seen_seq=(SELECT max(id) FROM bot_memory_events WHERE bot_id=$2)", other, bot)
}

func TestMemoryTopicNaturalNameAndSameDayEntries(t *testing.T) {
	f, dir, _ := personalFixture(t)
	call := func(args map[string]any, status int) map[string]any {
		t.Helper()
		return f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": args}, status)
	}
	const name = "会议 Café"
	first := call(map[string]any{"op": "add", "topic": "  会议 Cafe\u0301  ", "text": "初版约定\n### 子标题\n原文"}, 200)
	rel := testTopicPath(f, name)
	if !strings.HasPrefix(rel, "memory/t-") || strings.Contains(rel, name) {
		t.Fatal("display name became a filename")
	}
	path := filepath.Join(dir, rel)
	heading, _, _ := strings.Cut(memoryContents(t, path), "\n")
	second := call(map[string]any{"op": "add", "topic": name, "text": heading + "\n\n" + heading + "\n第二次追加"}, 200)
	body := memoryContents(t, path)
	if strings.Count(body, heading) != 1 || !strings.Contains(body, "### 子标题") || first["id"] == second["id"] {
		t.Fatal("date grouping changed the logical entries")
	}
	call(map[string]any{"op": "rename", "topic": name, "text": "新中文专题"}, 200)
	if testTopicPath(f, "新中文专题") != rel || memoryContents(t, path) != body {
		t.Fatal("rename moved or rewrote the topic")
	}
	for _, topic := range []string{rel, "新中文专题"} {
		got := call(map[string]any{"op": "find", "topic": topic}, 200)["sections"].([]any)
		if len(got) != 2 || got[1].(map[string]any)["entry_id"] != second["id"] {
			t.Fatal("lost logical entry")
		}
	}
	call(map[string]any{"op": "update", "topic": "新中文专题", "old_text": "初版约定\n### 子标题", "text": "终版约定\n### 子标题"}, 200)
	call(map[string]any{"op": "forget", "id": first["id"], "rev": 2}, 200)
	f.fact(`SELECT FROM memory_revisions WHERE entry_id=$1 AND status='current'`, second["id"])
	if got := memoryContents(t, path); strings.Contains(got, "终版约定") || !strings.Contains(got, "第二次追加") {
		t.Fatal("wrong entry removed")
	}
	for _, name := range []string{"../失效", "a\\b", ".hidden", "archive-2026-01", "名\n称"} {
		call(map[string]any{"op": "add", "topic": name, "text": "不可写"}, 400)
	}
}

func TestMemoryPreviewAndSensitiveWrites(t *testing.T) {
	for _, n := range []int{95, 96, 97} {
		v := strings.Repeat("👩🏽‍💻", n)
		want := v
		if n > 96 {
			want = strings.Repeat("👩🏽‍💻", 95) + "…"
		}
		if memoryPreview(v, 96) != want {
			t.Fatal("grapheme split", n)
		}
	}
	for _, tail := range []string{"（不能截断）", "(不能截断)", "`code span`", "https://example.test/long"} {
		s := strings.Repeat("例", 92)
		if memoryPreview(s+tail, 96) != s+"…" {
			t.Fatal("partial span", tail)
		}
	}
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	before := memoryContents(t, path)
	for _, text := range []string{"sk-" + strings.Repeat("x", 22), "-----BEGIN " + "RSA PRIVATE KEY-----", "~/.ssh/id_fixture", "/data/user-cli-homes/example", "token=" + strings.Repeat("a", 24)} {
		for _, args := range []map[string]any{{"note": text}, {"topic": "样例", "note": text}, {"topic": text, "note": "普通"}} {
			f.tool(f.sender, "save_memory", args, 400)
		}
	}
	if memoryContents(t, path) != before {
		t.Fatal("rejected input reached disk")
	}
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM bot_memory_save_requests) AND NOT EXISTS(SELECT FROM memory_topic_names)`)
}

func TestMemoryReadOnlyIngressBoundToActiveTurn(t *testing.T) {
	im := newIMFixture(t)
	f := collaborationFixture{t: t, ctx: im.ctx, a: im.a, p: im.p}
	event := im.external("feishu", "group")
	exec(f.ctx, f.a.db, "UPDATE connectors SET trust_mode='bot_judged' WHERE id=$1", event.ConnectorID)
	im.submit(event, "查阅")
	job, key := f.claim()
	c := f.a.calls[key]
	c.SourceMessageID = job.ID
	tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &c) })
	c.issueTools(map[string]any{"owner_memory_write": true})
	f.a.calls[key] = c
	got := f.tool(key, "read_memory_index", nil, 200)
	if got["projects"] != nil {
		t.Fatal("shared ingress received project notes")
	}
	f.tool(key, "save_memory", map[string]any{"note": "越权写入"}, 403)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", job.Session)
	f.tool(key, "read_memory_index", nil, 403)
}
