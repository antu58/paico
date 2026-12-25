package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func (f topicTest) contextMessage(session, content string) string {
	mid := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'user',$3,clock_timestamp(),'{"owner_workbench":true}')`, mid, session, content)
	return mid
}

func (f topicTest) contextTurn(message string) (protocol.TurnStartPayload, func()) {
	m, next := f.startOwnerBridge(message)
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	return d, func() {
		reply := "received"
		must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
		next(protocol.TurnCommitted)
	}
}

func TestContextBudget(t *testing.T) {
	small := contextBudget("", 4096)
	large := contextBudget("gpt-5", 4096)
	if small <= 0 || small >= large || contextBudget("gpt-5", 24000) >= large || contextBudget("gpt-5", protocol.MaxHostFrameBytes) > 0 {
		t.Fatalf("window or envelope not accounted: %d %d", small, large)
	}
	if contextTokens([]byte("abcdef")) >= contextTokens([]byte("中文🙂")) {
		t.Fatal("token estimate ignores CJK")
	}
}

func TestContextWindow(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	for i := range 17 {
		f.contextMessage(f.origin, fmt.Sprint(i))
	}
	plan := "  方案\n" + strings.Repeat("字", 2400) + "\n尾部决策：保留 B  \n"
	f.contextMessage(f.origin, plan)
	d, finish := f.contextTurn("continue")
	defer finish()
	var row struct{ Content string }
	must(json.Unmarshal(d.History[len(d.History)-1], &row))
	if len(d.History) != 18 || row.Content != plan {
		t.Fatalf("history count=%d tail preserved=%v", len(d.History), row.Content == plan)
	}
	f.fact(`SELECT 1 WHERE NOT EXISTS (SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
}

func TestContextRead(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	body := "开头\n" + strings.Repeat("检查🙂\n", 1100) + "middle-only" + strings.Repeat("排查", 800) + "末尾"
	mid := f.contextMessage(f.origin, body)
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "other")
	foreign := f.contextMessage(other, "other session")
	hidden := f.contextMessage(f.origin, "/Users/private-user/.ssh/example\nsk-fixtureprivate123\n"+body)
	d, finish := f.contextTurn(body)
	defer finish()
	if !slices.Contains(d.AllowedTools, "read_context") {
		t.Fatal("no scoped read grant")
	}
	for key, raw := range map[string]string{mid: string(d.History[0]), d.MessageID: string(d.Input)} {
		for _, want := range []string{"开头", "末尾", key, "context.read", fmt.Sprint(utf8.RuneCountInString(body)), "1102"} {
			if !strings.Contains(raw, want) {
				t.Fatalf("missing preview %q", want)
			}
		}
		if strings.Contains(raw, "middle-only") || len(raw) > len(body)/2 {
			t.Fatal("inline long input")
		}
		var full strings.Builder
		offset := 0
		for {
			part := f.action("context.read", map[string]any{"message_id": key, "offset": offset}, 200)
			chunk := part["content"].(string)
			if !utf8.ValidString(chunk) || utf8.RuneCountInString(chunk) > 4096 || chunk == "" {
				t.Fatal("invalid slice")
			}
			full.WriteString(chunk)
			if part["next_offset"] == nil {
				break
			}
			offset = int(part["next_offset"].(float64))
			if offset != utf8.RuneCountInString(full.String()) {
				t.Fatal("bad cursor")
			}
		}
		if full.String() != body {
			t.Fatal("message changed")
		}
	}
	for _, raw := range []string{string(d.History[1]), string(mustJSON(f.action("context.read", map[string]any{"message_id": hidden}, 200)))} {
		if strings.Contains(raw, "private-user") || strings.Contains(raw, "fixtureprivate") {
			t.Fatal("redaction bypass")
		}
	}
	if got := f.action("context.read", map[string]any{"message_id": hidden}, 200)["previous_message_id"]; got != mid {
		t.Fatal("broken history chain")
	}
	f.action("context.read", map[string]any{"message_id": foreign}, 403)
	otherOwner := f.p
	otherOwner.UserID = id()
	f.tool(f.cap(otherOwner, f.bots[0], f.origin, f.turn), "use_action", map[string]any{"action": "context.read", "input": map[string]any{"message_id": mid}}, 403)
	f.action("context.read", map[string]any{"message_id": mid, "offset": -1}, 400)
	f.action("context.read", map[string]any{"message_id": mid, "offset": 999999}, 400)
	for _, flag := range []string{"source", "sensitive"} {
		exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_build_object('owner_workbench',true,$2::text,'[]'::jsonb) WHERE id=$1`, mid, flag)
		f.action("context.read", map[string]any{"message_id": mid}, 403)
	}
}

func TestContextSearch(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	match := f.contextMessage(f.origin, strings.Repeat("文", 5000)+"原话-marker 乙")
	hidden := f.contextMessage(f.origin, "原话-marker 敏感")
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, hidden)
	f.contextMessage(f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "other"), "原话-marker 跨会话")
	f.contextMessage(f.origin, "sk-fixturesecret893")
	_, finish := f.contextTurn("翻原话")
	defer finish()
	query := map[string]any{"query": "原话-MARKER"}
	found := f.action("context.read", query, 200)["matches"].([]any)
	if len(found) != 1 || found[0].(map[string]any)["message_id"] != match {
		t.Fatal("query escaped scope")
	}
	part := f.action("context.read", map[string]any{"message_id": match, "offset": found[0].(map[string]any)["offset"]}, 200)
	if part["content"] != "原话-marker 乙" {
		t.Fatal("wrong code point offset")
	}
	if len(f.action("context.read", map[string]any{"query": "fixturesecret893"}, 200)["matches"].([]any)) != 0 {
		t.Fatal("redaction oracle")
	}
	f.action("context.read", map[string]any{"query": "原话", "message_id": match}, 400)
	other := f.p
	other.UserID = id()
	f.tool(f.cap(other, f.bots[0], f.origin, f.turn), "use_action", map[string]any{"action": "context.read", "input": query}, 403)
}

func TestContextSoft(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	for i := range 20 {
		f.contextMessage(f.origin, fmt.Sprintf("目标 %d %s", i, strings.Repeat("字", 400)))
	}
	d, finish := f.contextTurn("continue")
	if len(d.History) != 20 {
		t.Errorf("soft threshold blocked the current turn: %d", len(d.History))
	}
	if _, ok := f.a.contextPlans.Load(f.origin); ok {
		t.Fatal("prepared before committed answer")
	}
	finish()
	f.fact(`SELECT 1 WHERE NOT EXISTS (SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
	queueEventually(t, func() bool { _, ready := f.a.contextPlans.Load(f.origin); return ready })
	again, finish := f.contextTurn("continue")
	defer finish()
	if len(again.History) >= 20 || !strings.Contains(string(again.History[0]), "goals") {
		t.Fatal("checkpoint not applied")
	}
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=1`, f.origin)
}

func TestContextFallback(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	for i := range 20 {
		f.contextMessage(f.origin, fmt.Sprintf("目标 %d %s", i, strings.Repeat("文", 200)))
	}
	_, finish := f.contextTurn("continue")
	defer finish()
	c := f.a.calls[f.sender]
	c.host = nil
	// Read-only forces snapshot insertion to fail without changing the schema.
	tx, err := f.a.db.BeginTx(f.ctx, &sql.TxOptions{ReadOnly: true})
	must(err)
	defer tx.Rollback()
	if n := len(f.a.ownerContext(f.ctx, tx, c, nil, 5000, 95)); n != 20 {
		t.Fatalf("premature compaction: %d", n)
	}
	history := f.a.ownerContext(f.ctx, tx, c, nil, 4400, 95)
	if !strings.Contains(string(history[0]), "goals") || !strings.Contains(string(history[len(history)-1]), "目标 19") || len(history) >= 20 {
		t.Fatal("no usable fallback")
	}
	if exists(f.ctx, tx, "SELECT FROM session_messages WHERE session_id=$1 AND role='system'", f.origin) {
		t.Fatal("announced failed snapshot")
	}
	must(tx.Commit())
}

func TestContextCompaction(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	get := hostRead(t, f.a)
	original := f.contextMessage(f.origin, "需求：重建索引\n已完成：初审\n决策：保留旧索引\n报错：锁冲突，修复：退避\n待办：复验\n禁止发布\n纠偏：仅开发库\n缺口：缺验收记录")
	fill := func() {
		for i := range 48 {
			f.contextMessage(f.origin, fmt.Sprintf("记录 %d %s end-%d", i, strings.Repeat("文", 1450), i))
		}
	}
	fill()
	var base struct{ Cursor string }
	must(json.Unmarshal(get(f.p, "workspace?message_limit=1&history_id="+f.origin, 200), &base))
	check := func(want int, sensitive bool) {
		var unread int
		must(f.a.db.QueryRow("SELECT unread_count FROM bot_sessions WHERE id=$1", f.origin).Scan(&unread))
		d, finish := f.contextTurn("continue")
		defer finish()
		history := string(mustJSON(d.History))
		if want == 1 && !sensitive {
			// Rehydrate from the database alone: no retained Host or CLI history.
			c := f.a.calls[f.sender]
			c.host = nil
			restart := &app{db: f.a.db, sourceSecret: f.a.sourceSecret}
			tx(f.ctx, restart.db, func(q *sql.Tx) {
				for _, engine := range []string{"pi-agent", "agy", "codex"} {
					c.ChatEngine = engine
					restored := restart.ownerContext(f.ctx, q, c, nil, contextBudget("gpt-5", 4096), 95)
					if string(restored[0]) != string(d.History[0]) {
						t.Fatalf("snapshot changed on %s", engine)
					}
				}
			})
		}
		if len(d.History) < 5 || len(d.History) >= 49 || !strings.Contains(history, "end-47") || !strings.Contains(history, "end-44") {
			t.Errorf("wrong compaction boundary: %d", len(d.History))
		}
		for _, key := range []string{"goals", "progress", "decisions", "pitfalls_and_fixes", "active_and_todo", "constraints", "corrections", "gaps", "context.read"} {
			if !strings.Contains(string(d.History[0]), key) {
				t.Fatalf("missing summary field %s", key)
			}
		}
		for _, value := range []string{"重建索引", "初审", "保留旧索引", "退避", "复验", "禁止发布", "仅开发库", "缺验收记录"} {
			if strings.Contains(history, value) == sensitive {
				t.Fatalf("stale or missing %s", value)
			}
		}
		f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND role='system' AND status='sent' AND content='' AND (queue_input#>>'{context_compaction,summarized_messages}')::int>0 HAVING count(*)=$2`, f.origin, want)
		f.fact(`SELECT FROM event_outbox e JOIN session_messages m ON m.id=e.resource_id WHERE m.session_id=$1 AND e.type='message.created' AND m.queue_input ? 'context_compaction' AND e.payload=jsonb_build_object('session_id',m.session_id,'role','system','operation','insert','created_at',m.created_at,'context_compaction',m.queue_input->'context_compaction') HAVING count(*)=$2`, f.origin, want)
		raw := get(f.p, "sessions/"+f.origin+"/messages?message_limit=5", 200)
		if want == 1 && !sensitive && (!strings.Contains(string(raw), `"summarized_messages"`) || strings.Contains(string(raw), "context_snapshot") || strings.Contains(string(raw), "context_cursor") || strings.Contains(string(raw), "重建索引")) {
			t.Fatal("unsafe history projection")
		}
		f.fact(`SELECT 1 WHERE NOT EXISTS (SELECT FROM notification_intents n JOIN session_messages m ON m.id=n.message_id WHERE m.session_id=$1 AND m.queue_input ? 'context_compaction')`, f.origin)
		f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND unread_count=$3 AND last_message_preview='continue'`, f.origin, f.turn, unread)
	}
	check(1, false)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND (queue_input#>>'{context_compaction,summarized_messages}')::int=45 AND NOT (queue_input->>'context_snapshot' LIKE '%重建索引%')`, f.origin)
	delta := get(f.p, "workspace/delta?domains=sessions&message_limit=4&since="+url.QueryEscape(base.Cursor), 200)
	if !strings.Contains(string(delta), "summarized_messages") || strings.Contains(string(delta), "context_snapshot") {
		t.Fatal("unsafe delta")
	}
	check(1, false)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, original)
	check(1, true)
	fill()
	check(2, true)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_snapshot}','"corrupt"') WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
	check(2, true)
	f.fact(`SELECT FROM session_messages WHERE id=$1 AND content LIKE '%重建索引%'`, original)
}
