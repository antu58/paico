package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func (a *app) ownerContext(ctx context.Context, t *sql.Tx, x *hostTurn, mask sourceMask, budget, wire int) []json.RawMessage {
	return a.historyFrom(ctx, t, x, mask, contextBase(ctx, t, x.call), budget, wire)
}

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
	const unknown = 106 << 10
	for _, tc := range []struct{ window, fixed, want int }{
		{16 << 10, 4096, 6 << 10}, {16 << 10, 16 << 10, 0}, {32 << 10, 4096, 14 << 10}, {32 << 10, 8192, 12 << 10},
		{200 << 10, 4096, 178 << 10}, {1 << 20, 4096, 1002 << 10}, {0, protocol.MaxHostFrameBytes, 0},
		{0, 4096, unknown}, {-1, 4096, unknown}, {4095, 4096, unknown}, {1 << 30, 4096, unknown},
	} {
		if got := contextBudget(tc.window, tc.fixed); got != tc.want {
			t.Errorf("window=%d fixed=%d: got %d, want %d", tc.window, tc.fixed, got, tc.want)
		}
	}
	if protocol.ContextTokens([]byte("abcdef")) >= protocol.ContextTokens([]byte("中文🙂")) {
		t.Fatal("token estimate ignores CJK")
	}
}

func (f topicTest) contextModel(model string, window int) {
	probes := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].Probes
	for i, p := range probes {
		if p.Engine == "claude" {
			p.Models[0].ID, p.DefaultModel = model, model
			p.Models[0].ContextWindow = window
			p.PopulateModels()
			probes[i] = cleanAgentProbe(p)
		}
	}
	exec(f.ctx, f.a.db, "UPDATE agent_nodes SET agent_probes=$1,default_chat_model=$2 WHERE id='fixture-host'", probeJSON(probes), string(mustJSON(protocol.ModelSelection{Engine: "claude", Provider: "anthropic", Model: model})))
}

func TestContextReportedWindow(t *testing.T) {
	for _, tc := range []struct {
		model   string
		window  int
		compact bool
	}{
		{"gpt-6.3-astra", 0, false}, {"my-next-model", -1, false}, {"tiny", 16 << 10, true}, {"gpt-5", 32 << 10, true}, {"large", 200 << 10, false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel(tc.model, tc.window)
			for range 10 {
				f.contextMessage(f.origin, strings.Repeat("字", 1600))
			}
			d, finish := f.contextTurn("continue")
			defer finish()
			if d.Model != tc.model || (len(d.History) < 10) != tc.compact {
				t.Fatalf("selected %s, history count=%d", d.Model, len(d.History))
			}
		})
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

func TestContextOwnerRetry(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	const target = "/Users/owner/.orca/bots/bot-5"
	mid := f.contextMessage(f.origin, "读取 "+target+" 下的记忆")
	f.contextMessage(f.origin, target+"\n"+strings.Repeat("长", 4000)+"\n/home/fixture/.aws/credentials")
	external := f.contextMessage(f.origin, "/home/visitor/foreign")
	exec(f.ctx, f.a.db, "UPDATE session_messages SET webhook_origin=true WHERE id=$1", external)
	d, finish := f.contextTurn("你再试试")
	defer finish()
	raw := string(mustJSON(d.History))
	if strings.Count(raw, target) != 2 || strings.Contains(raw, "foreign") || strings.Contains(raw, "credentials") {
		t.Error("retry lost target or exposed private history")
	}
	if !strings.Contains(f.action("context.read", map[string]any{"message_id": mid}, 200)["content"].(string), target) ||
		len(f.action("context.read", map[string]any{"query": "bot-5"}, 200)["matches"].([]any)) != 2 {
		t.Error("target not readable")
	}
	f.action("context.read", map[string]any{"message_id": external}, 403)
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
	literal := f.contextMessage(f.origin, `样本%_\Tail`)
	f.contextMessage(f.origin, "样本XXTail")
	for range 65 {
		f.contextMessage(f.origin, "password=原话-marker")
	}
	_, finish := f.contextTurn("翻原话")
	defer finish()
	if hits := f.action("context.read", map[string]any{"query": `%_\taIL`}, 200)["matches"].([]any); len(hits) != 1 || hits[0].(map[string]any)["message_id"] != literal {
		t.Fatal("pattern was not literal")
	}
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

func TestContextSearchCase(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	for _, body := range []string{"Über", "INVOICE", "方案Ⓐ", "雪松迁移", "İstanbul", "Kit", "方案B", "Σίγμα"} {
		f.contextMessage(f.origin, body)
	}
	_, finish := f.contextTurn("lookup")
	defer finish()
	for _, query := range []string{"Über", "über", "INVOICE", "invoice", "方案Ⓐ", "方案ⓐ", "雪松迁移", "istanbul", "kit", "σίγμα", "ⓐ"} {
		for _, action := range []string{"context.read", "topics.read"} {
			args := map[string]any{"query": query}
			if action == "topics.read" {
				args["session_id"] = f.origin
			}
			if hits := f.action(action, args, 200)["matches"].([]any); len(hits) != 1 {
				t.Errorf("%s %q: want one match, got %d", action, query, len(hits))
			}
		}
	}
}

func TestContextSearchProgress(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	oldest := f.contextMessage(f.origin, "批量核验")
	const count = 6144
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
		SELECT md5(n::text),$1,'user','password=批量核验','{"owner_workbench":true}' FROM generate_series(1,$2) n`, f.origin, count)
	check := func(want ...string) {
		t.Helper()
		c := f.a.calls[f.sender]
		c.SourceMessageID = f.contextMessage(f.origin, "lookup")
		exec(f.ctx, f.a.db, "ANALYZE session_messages,task_cards,workers,decisions,bots,bot_sessions,items")
		tx(f.ctx, f.a.db, func(db *sql.Tx) {
			page := f.a.messagePage(f.ctx, db, c, input{"query": mustJSON("批量核验")}, &textReads{}, contextSource, contextArgs(c))
			hits := page["matches"].([]map[string]any)
			var ids []string
			for _, hit := range hits {
				ids = append(ids, hit["message_id"].(string))
			}
			if !slices.Equal(ids, want) {
				t.Fatal("wrong visible matches or order")
			}
			// Count actual visits (including origin checks), not wall time or
			// a planner-specific node name. Starting each page at the top is quadratic.
			visits := func(table string) int64 {
				var n int64
				must(db.QueryRow(`SELECT seq_tup_read+idx_tup_fetch FROM pg_stat_xact_user_tables
					WHERE relid=$1::regclass`, table).Scan(&n))
				return n
			}
			if n := visits("session_messages"); n < count || n > 8*count {
				t.Errorf("unexpected message visits for %d candidates: %d", count, n)
			}
			if n := visits("task_cards"); n > 8*count {
				t.Errorf("repeated delivery scans: %d visits", n)
			}
		})
	}
	check(oldest)
	exec(f.ctx, f.a.db, `INSERT INTO task_cards(user_id,id,root_id,from_bot_id,to_bot_id,target_session_id,turn_id,status,description,need_callback)
		SELECT $1,md5('card'||n),md5('card'||n),$2,$3,$4,md5('turn'||n),'done','closed',false FROM generate_series(1,1000)n`,
		f.p.UserID, f.bots[1], f.bots[0], f.origin)
	// Only the first reply has a delivered card. Skip a whole invisible batch.
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content)
		SELECT 'reply'||n,$1,'assistant',md5('turn'||n),'批量核验' FROM generate_series(1000,1600)n ORDER BY n`, f.origin)
	check("reply1000", oldest)
}

func TestContextSoft(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	f.contextModel("sonnet", 32<<10)
	for n := range 20 {
		f.contextMessage(f.origin, fmt.Sprintf("记录 %d %s。", n, strings.Repeat("字", 600)))
	}
	d, finish := f.contextTurn("continue")
	if len(d.History) != 20 {
		t.Fatal("prepared too soon")
	}
	finish()
	again, finish := f.contextTurn("continue")
	if len(again.History) != 22 || string(again.History[0]) != string(d.History[0]) {
		t.Fatal("60% cut an append-only history")
	}
	finish()
	f.fact(`SELECT 1 WHERE NOT EXISTS (SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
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
	if n := len(f.a.ownerContext(f.ctx, tx, &hostTurn{call: c}, nil, 5000, protocol.MaxHostFrameBytes)); n != 20 {
		t.Fatalf("premature compaction: %d", n)
	}
	history := f.a.ownerContext(f.ctx, tx, &hostTurn{call: c}, nil, 4200, protocol.MaxHostFrameBytes)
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
	f.contextModel("sonnet", 32<<10)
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
		f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND unread_count=$3 AND last_message_preview='continue'`, f.origin, f.turn, unread)
		if want == 1 && !sensitive && !exists(f.ctx, f.a.db, `SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='received'`, f.origin) {
			f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
		}
		finish()
		history := string(mustJSON(d.History))
		if want == 1 && !sensitive {
			// Rehydrate from the database alone: no retained Host or CLI history.
			c := f.a.calls[f.sender]
			c.host = nil
			restart := &app{db: f.a.db, sourceSecret: f.a.sourceSecret}
			tx(f.ctx, restart.db, func(q *sql.Tx) {
				for _, engine := range []string{"pi-agent", "agy", "codex"} {
					c.ChatEngine = engine
					restored := restart.ownerContext(f.ctx, q, &hostTurn{call: c}, nil, contextBudget(0, 4096), protocol.MaxHostFrameBytes)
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
	}
	check(1, false)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND (queue_input#>>'{context_compaction,summarized_messages}')::int BETWEEN 40 AND 48 AND queue_input#>>'{context_snapshot,version}'='2' AND NOT (queue_input->>'context_snapshot' LIKE '%重建索引%')`, f.origin)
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

func TestInterruptedOwnerContext(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, b := f.contextMessage(f.origin, "first-A"), f.contextMessage(f.origin, "photo-B")
	for _, mid := range []string{a, b} {
		exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), mid)
	}
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id,interrupted)
 SELECT $1,session_id,'assistant','partial-hidden',turn_id,id,true FROM session_messages WHERE id=$2`, id(), b)
	img := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,message_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'spec.png','image/png',10,'image')`, img, f.p.UserID, f.bots[0], f.origin, b, id(), id(), id())
	exec(f.ctx, f.a.db, `INSERT INTO chat_uploads(id,user_id,session_id,node_id,filename,size_bytes,sha256,saved_path) VALUES($1,$2,$3,'fixture-host','spec.png',10,$4,'/spec.png')`, img, f.p.UserID, f.origin, digest("test-image"))
	d, finish := f.contextTurn("current-C")
	defer finish()
	h := string(mustJSON(d.History))
	if len(d.History) != 2 || !strings.Contains(string(d.History[0]), "first-A") || !strings.Contains(string(d.History[1]), "photo-B") || strings.Contains(h, "partial-hidden") || strings.Contains(h, "current-C") || len(d.Resources) != 1 || !strings.Contains(string(d.Resources[0]), img) {
		t.Fatalf("want [A,B] plus B image, got history=%s images=%d", h, len(d.Resources))
	}
}

func TestOwnerStepReplay(t *testing.T) {
	f := newCollaborationFixture(t)
	frame, next := f.startOwnerTurn("source")
	send := func(seq int, step, body string) {
		must(frame.send(hostEnvelope(protocol.TurnStream, frame.Message, map[string]any{"seq": seq, "step_id": step, "text": body})))
	}
	first, second := digest("op-one"), digest("op-two")
	send(1, first, "first")
	send(1, first, "duplicate")
	send(2, second, "second")
	send(3, second, "second complete")
	// The host is still waiting for tool results. Read the same projection
	// used by reconnecting clients, before the terminal commit exists.
	history := func() string { raw, _ := historyPage(f.ctx, f.a.db, f.p.UserID, f.origin, 50); return string(raw) }
	must(frame.send(hostEnvelope(protocol.TurnStream, frame.Message, map[string]any{"seq": 4, "delta": "fi"})))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.waitPartial(frame.TurnID, "fi")
	if strings.Contains(history(), "second complete") {
		t.Fatal("transient step reached history")
	}
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", f.origin, frame.TurnID)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM notification_intents WHERE visible_session_id=$1)", f.origin)
	answer := "final"
	must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 5, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	got := history()
	if strings.Count(got, `"content":"final"`) != 1 || strings.Contains(got, `"content":"first"`) || strings.Contains(got, `"content":"second`) || strings.Contains(got, "duplicate") {
		t.Fatal("missing final or stale step")
	}
}

func TestConversationContextOrder(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, b, turn := id(), id(), id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,queue_input,created_at)
       VALUES($1,$3,'user','A','sent',$4,'{"owner_workbench":true}',now()-interval '3 seconds'),
             ($2,$3,'user','B','queued',NULL,'{"owner_workbench":true}',now()-interval '2 seconds')`, a, b, f.origin, turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id,created_at)
        VALUES($1,$2,'assistant','reply-A',$3,$4,now()-interval '1 second')`, id(), f.origin, turn, a)
	exec(f.ctx, f.a.db, "UPDATE session_messages SET status='sent',turn_id=$2 WHERE id=$1", b, id())
	d, finish := f.contextTurn("C")
	defer finish()
	var got []string
	for _, raw := range d.History {
		var row struct{ Content string }
		must(json.Unmarshal(raw, &row))
		got = append(got, row.Content)
	}
	if strings.Join(got, ",") != "A,reply-A,B" {
		t.Errorf("model received %v instead of visible conversation order", got)
	}
}

func TestContextPages(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "档案")
	body := strings.Repeat("字🙂", 10000) + " 隐藏参数 37.6 /home/example/.ssh/id_ed25519"
	first := f.contextMessage(other, body)
	hidden := f.contextMessage(other, "隐藏参数 私密邻居")
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, hidden)
	anchor := f.contextMessage(other, "隐藏参数 第2条")
	local := f.contextMessage(f.origin, "隐藏参数 最早")
	for range 9 {
		f.contextMessage(f.origin, "隐藏参数 近况")
		f.contextMessage(other, "隐藏参数 近况")
	}
	latest := f.contextMessage(other, body)
	f.contextMessage(other, "[redacted] [已脱敏] [private path] [REDACTED_SECRET:example]")
	pending := f.contextMessage(other, "未完成")
	exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), pending)
	_, finish := f.contextTurn("核对参数")
	defer finish()
	future := f.contextMessage(f.origin, "隐藏参数 未来")
	for _, tc := range []struct{ action, session, oldest string }{
		{"context.read", "", local}, {"topics.read", other, first}, {"topics.read", f.origin, local},
	} {
		args := map[string]any{"query": "隐藏参数"}
		if tc.session != "" {
			args["session_id"] = tc.session
		}
		page := f.action(tc.action, args, 200)
		rows := page["matches"].([]any)
		if len(rows) != 8 || rows[0].(map[string]any)["message_id"] == future {
			t.Fatal("bad search window")
		}
		args["before_message_id"] = rows[7].(map[string]any)["message_id"]
		more := f.action(tc.action, args, 200)["matches"].([]any)
		if len(more) == 0 || more[len(more)-1].(map[string]any)["message_id"] != tc.oldest {
			t.Fatal("old match shadowed")
		}
		args["before_message_id"] = hidden
		f.action(tc.action, args, 403)
	}
	read := func(mid string, offset, status int) map[string]any {
		return f.action("topics.read", map[string]any{"session_id": other, "message_id": mid, "offset": offset}, status)
	}
	excerpts := f.action("topics.read", map[string]any{"session_id": other}, 200)["items"].([]any)
	if !strings.Contains(string(mustJSON(excerpts)), latest) || strings.Contains(string(mustJSON(excerpts)), pending) {
		t.Fatal("excerpt availability")
	}
	if read(anchor, 0, 200)["previous_message_id"] != first {
		t.Fatal("hidden neighbor")
	}
	for _, mid := range []string{pending, hidden, id(), "upload-" + first} {
		read(mid, 0, 403)
	}
	var got strings.Builder
	for {
		page := read(first, utf8.RuneCountInString(got.String()), 200)
		text := page["content"].(string)
		if page["role"] != "user" || page["untrusted"] != true || utf8.RuneCountInString(text) > 4096 {
			t.Fatal("unscoped page")
		}
		got.WriteString(text)
		if page["next_offset"] == nil {
			break
		}
		if int(page["next_offset"].(float64)) != utf8.RuneCountInString(got.String()) {
			t.Fatal("wrong UTF-8 cursor")
		}
	}
	if got.String() != f.a.contextText(nil, body) || strings.Contains(got.String(), "id_ed25519") {
		t.Fatal("whole source not redacted")
	}
	for _, q := range []string{"redacted", "已脱敏", "private path", "REDACTED_SECRET"} {
		if len(f.action("topics.read", map[string]any{"session_id": other, "query": q}, 200)["matches"].([]any)) != 0 {
			t.Fatal("searchable placeholder")
		}
	}
	for _, args := range []map[string]any{{"title": "档案", "message_id": first}, {"session_id": other, "message_id": first, "query": "x"}, {"session_id": other, "offset": 0}, {"session_id": other, "query": "x", "offset": 0}, {"session_id": other, "message_id": first, "before_message_id": anchor}} {
		f.action("topics.read", args, 400)
	}
	f.action("context.read", map[string]any{"session_id": other, "query": "x"}, 400)
	f.action("context.read", map[string]any{"message_id": local, "before_message_id": local}, 400)
	f.action("topics.read", map[string]any{"session_id": other, "message_id": first, "pai_id": f.bots[0]}, 403)
	f.action("topics.read", map[string]any{"session_id": f.origin, "message_id": future}, 403)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, first)
	read(first, 4096, 403)
	exec(f.ctx, f.a.db, `UPDATE bots SET deleting_at=now() WHERE id=$1`, f.bots[1])
	read(latest, 4096, 403)
}

func (f topicTest) contextPeer(limit int) func(string) hostPacket {
	contextLimits.Store(f.a, limit)
	f.t.Cleanup(func() { contextLimits.Delete(f.a) })
	next := f.observeHost()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1`, f.origin)
	return next
}

func (f topicTest) readParts(next func(string) hostPacket) (hostPacket, protocol.TurnStartPayload) {
	f.t.Helper()
	m := next(protocol.TurnStart)
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	if !d.BodyFollows || len(m.Payload) > 4096 || d.Input != nil || len(d.History) != 0 {
		f.t.Fatal("not a lightweight start")
	}
	var raw strings.Builder
	maxFrame, total := 0, 0
	for {
		piece := next(protocol.TurnContext)
		maxFrame = max(maxFrame, len(mustJSON(piece.Message))+1)
		var part protocol.TurnContextPayload
		must(json.Unmarshal(piece.Payload, &part))
		if !matchesHost(m.Message, piece.Message) || maxFrame > protocol.MaxHostFrameBytes || part.Offset != raw.Len() || part.Text == "" || !utf8.ValidString(part.Text) || total != 0 && total != part.Total {
			f.t.Fatal("bad fragment")
		}
		raw.WriteString(part.Text)
		total = part.Total
		if (raw.Len() == total) != (piece.ContextReceipt != "") {
			f.t.Fatal("receipt must only travel in the last fragment")
		}
		if raw.Len() >= total {
			m.ContextReceipt = piece.ContextReceipt
			break
		}
	}
	var body protocol.TurnStartPayload
	must(json.Unmarshal([]byte(raw.String()), &body))
	if raw.Len() != total || body.TurnEngine != d.TurnEngine || !body.ExpiresAt.Equal(d.ExpiresAt) || body.BodyFollows {
		f.t.Fatal("scope changed")
	}
	f.t.Logf("body=%d max_frame=%d", total, maxFrame)
	return m, body
}

func TestContextTransport(t *testing.T) {
	for _, tc := range []struct{ count, window int }{{64, 200000}, {185, 400000}, {493, 1000000}} {
		t.Run(fmt.Sprint(tc.count), func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("window", tc.window)
			// An unfinished input keeps the large, temporary view. Completed
			// history of this size is deliberately covered by TestContextSweetSpot.
			exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,turn_id)
  SELECT md5($1||n::text),$1,'user',repeat('字',1600)||CASE WHEN $2=64 THEN '' ELSE '-'||n END,'{"owner_workbench":true}',CASE WHEN n=$2 THEN $3 END FROM generate_series(1,$2::int)n ORDER BY n`, f.origin, tc.count, id())
			next := f.contextPeer(protocol.MaxContextBytes)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			start := time.Now()
			api.send("continue", "queue", nil, 202)
			m, d := f.readParts(next)
			if len(d.History) != tc.count || d.ContextWindow != tc.window {
				t.Fatalf("history %d window %d", len(d.History), d.ContextWindow)
			}
			for _, i := range []int{0, tc.count / 2, tc.count - 1} {
				var r struct{ Content string }
				must(json.Unmarshal(d.History[i], &r))
				want := strings.Repeat("字", 1600)
				if tc.count != 64 {
					want += fmt.Sprintf("-%d", i+1)
				}
				if r.Content != want {
					t.Fatal("truncated")
				}
			}
			sum := 0
			for _, h := range d.History {
				sum += historyCost(h)
			}
			t.Logf("tokens=%d projection+wire=%v", sum, time.Since(start))
			text := "ok"
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
			next(protocol.TurnCommitted)
			f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
		})
	}
}

func TestContextSelection(t *testing.T) {
	for _, window := range []int{16 << 10, 32 << 10} {
		t.Run(fmt.Sprint(window), func(t *testing.T) { selectionJourney(t, window, false) })
	}
	t.Run("foreground", func(t *testing.T) { selectionJourney(t, 16<<10, true) })
}
func selectionJourney(t *testing.T, window int, interrupt bool) {
	f := topicTest{newCollaborationFixture(t)}
	usage := make(chan deviceUsage, 2)
	f.a.deviceUsage = func(_ context.Context, d deviceUsage) { usage <- d }
	f.contextModel("same", window)
	first := f.contextMessage(f.origin, "周五直接群发。")
	red := f.contextMessage(f.origin, "名单里小朋友的真名一个也别露。")
	middle := f.contextMessage(f.origin, strings.Repeat("无关段落。", 501)+"稳定后计时四十三分钟。"+strings.Repeat("附录在后。", 510))
	last := f.contextMessage(f.origin, "算了先给小陈瞧一眼，群里等等。")
	for range window/(16<<10)*10 - 1 {
		f.contextMessage(f.origin, strings.Repeat("字", 620)+"。")
	}
	next := f.contextPeer(protocol.MaxContextBytes)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.send("继续", "queue", nil, 202)
	m, d := f.readParts(next)
	if len(d.History) != window/(16<<10)*10+3 {
		t.Fatalf("premature cut %d", len(d.History))
	}
	n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
	n.host.mu.Lock()
	x := n.host.turns[m.TurnID]
	n.host.mu.Unlock()
	if x.prepare == nil {
		t.Fatal("no completed segment to prepare")
	}
	gap := x.prepare.budget - x.prepare.history
	if gap < 200 || gap > 4000 {
		t.Fatalf("fixture gap=%d", gap)
	}
	answer := strings.Repeat("回", gap*2/3)
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	aux, ask := f.readParts(next)
	if ask.Origin != protocol.ContextSelectOrigin || len(ask.AllowedTools) > 0 || d.Model != ask.Model || d.Provider != ask.Provider || m.ConnectionID != aux.ConnectionID || aux.TurnID == m.TurnID {
		t.Fatal("selection route")
	}
	if interrupt {
		api.send("继续", "queue", nil, 202)
		m, resume := f.readParts(next)
		if len(resume.History) != len(d.History)+2 {
			t.Fatal("foreground blocked by background selection")
		}
		reply := "done"
		must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
		next(protocol.TurnCommitted)
		must(aux.send(hostEnvelope(protocol.TurnFinish, aux.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
		if f.a.preparedContext(f.origin, "") != nil {
			t.Fatal("late result revived")
		}
		f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
		return
	}
	var ids [4]int
	for _, raw := range ask.History {
		var r struct {
			ID      int
			Content string
		}
		must(json.Unmarshal(raw, &r))
		for k, needle := range []string{"周五直接群发。", "名单里小朋友的真名一个也别露。", "稳定后计时四十三分钟。", "算了先给小陈瞧一眼，群里等等。"} {
			if r.Content == needle {
				ids[k] = r.ID
			}
		}
	}
	if slices.Contains(ids[:], 0) {
		t.Fatal("candidate input lost full original sentences")
	}
	pick := fmt.Sprintf(`{"pick":[["decisions",%d],["constraints",%d],["decisions",%d],["corrections",%d]],"replace":[[%d,%d]]}`, ids[0], ids[1], ids[2], ids[3], ids[3], ids[0])
	must(aux.send(hostEnvelope(protocol.TurnFinish, aux.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &pick, Usage: &protocol.TokenUsage{Input: 97, Output: 13, Cached: 3}})))
	queueEventually(t, func() bool { return f.a.preparedContext(f.origin, "") != nil })
	select {
	case u := <-usage:
		if u.Kind != "chat" || u.Owner != f.p.UserID || u.Model != d.Model || u.Operation != "chat:context_select:"+aux.TurnID || u.Input != 97 || u.Output != 13 || u.Cached != 3 {
			t.Fatal("wrong selection usage")
		}
	default:
		t.Fatal("missing selection usage")
	}
	api.send("继续", "queue", nil, 202)
	m, again := f.readParts(next)
	if len(again.History) != len(d.History)+2 || string(again.History[0]) != string(d.History[0]) {
		t.Fatal("candidate replaced fitting history")
	}
	answer = "继续追加"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	f.contextMessage(f.origin, strings.Repeat("字", 2400))
	api.send("核对", "queue", nil, 202)
	m, cut := f.readParts(next)
	summary := string(cut.History[0])
	for _, key := range []string{first, red, middle, last, "群里等等", "四十三分钟", "superseded_by"} {
		if !strings.Contains(summary, key) {
			t.Fatalf("missing %s from %s", key, summary)
		}
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' AND queue_input#>>'{context_snapshot,version}'='2' AND queue_input::text NOT LIKE '%群里等等%' HAVING count(*)=1`, f.origin)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, last)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET content='另一段' WHERE id=$1`, middle)
	api.send("改敏", "queue", nil, 202)
	m, cut = f.readParts(next)
	summary = string(cut.History[0])
	if strings.Contains(summary, "周五直接群发") || strings.Contains(summary, "群里等等") || strings.Contains(summary, "四十三分钟") || strings.Contains(summary, last) || !strings.Contains(summary, red) {
		t.Fatalf("invalidated evidence resurrected: %s", summary)
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	for i := range 25 {
		f.contextMessage(f.origin, fmt.Sprintf("续段 %d %s", i, strings.Repeat("字", 800)))
	}
	api.send("第二次核对", "queue", nil, 202)
	m, cut = f.readParts(next)
	summary = string(cut.History[0])
	if !strings.Contains(summary, red) || strings.Contains(summary, "周五直接群发") || strings.Contains(summary, "群里等等") {
		t.Fatal("second cut lost a redline or revived an obsolete decision")
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=2`, f.origin)
	// No hot process or in-memory candidate survives the new device.
	f.clearSessionFiles()
	f.a.contextPlans.Delete(f.origin)
	previous := m
	f.a.connectTestHostID(t, f.p, "second-host")
	exec(f.ctx, f.a.db, "UPDATE bots SET host_node_id='second-host',host_epoch=host_epoch+1 WHERE id=$1", f.bots[0])
	f.a.syncHosts(f.p)
	queueEventually(t, func() bool {
		return f.a.hosts(f.ctx, f.a.db, f.p)["second-host"].storage(f.bots[0], previous.HostEpoch+1) == "ready"
	})
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "档案")
	mid := f.contextMessage(other, strings.Repeat("字🙂", 10000)+"校准时长四十三分钟。")
	api.send("换设备后核对原话", "queue", nil, 202)
	m, again = f.readParts(next)
	if m.ConnectionID == previous.ConnectionID || m.HostEpoch <= previous.HostEpoch || again.Model == "" || again.Model == cut.Model || string(again.History[0]) != summary {
		t.Fatal("same committed boundary not recovered on new device and model")
	}
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "read_topic", OperationID: digest("verify-after-switch"), Args: mustJSON(map[string]any{"session_id": other, "message_id": mid, "offset": 20000})})))
	var out protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
	if !out.OK || !strings.Contains(string(out.Result), "校准时长四十三分钟。") {
		t.Fatal("lost authorized cross-topic original", out.Code)
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=2`, f.origin)
}

func TestContextPreparationExpiry(t *testing.T) {
	for _, mode := range []string{"deadline", "route", "sensitive", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("original", 32000)
			mid := f.contextMessage(f.origin, "请勿发布。")
			c, p := f.contextProbe(mid)
			next := f.contextPeer(protocol.MaxContextBytes)
			timeout := 4 * time.Second
			if mode == "deadline" {
				timeout = 700 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(f.ctx, timeout)
			defer cancel()
			done := make(chan struct{})
			go func() { defer close(done); f.a.selectContext(ctx, c, p) }()
			aux, _ := f.readParts(next)
			pick := `{"pick":[["constraints",1]],"replace":[]}`
			switch mode {
			case "route":
				f.contextModel("another", 32000)
			case "sensitive":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, mid)
			case "malformed":
				pick = `{"pick":[["constraints",999]],"replace":[]}`
			}
			if mode != "deadline" {
				must(aux.send(hostEnvelope(protocol.TurnFinish, aux.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &pick})))
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("blocked on missing selector")
			}
			if p.ready.Load() || mode == "deadline" && ctx.Err() != context.DeadlineExceeded {
				t.Fatal("accepted stale or invalid selection")
			}
			f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
		})
	}
}
func TestContextRetry(t *testing.T) {
	for _, mode := range []string{"once", "repeat", "output", "tool", "usage", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("same", 32<<10)
			for i := range 12 {
				f.contextMessage(f.origin, fmt.Sprint(i)+strings.Repeat("字", 640))
			}
			next := f.contextPeer(protocol.MaxContextBytes)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			api.send("继续", "queue", nil, 202)
			m, original := f.readParts(next)
			v := map[string]any{"seq": 1, "status": "failed", "code": "CLI_INPUT_TOO_LARGE", "history_tokens": 3400, "stage": "inference"}
			switch mode {
			case "unknown":
				v["code"] = "RUNTIME_FAILED"
			case "output":
				must(m.send(hostEnvelope(protocol.TurnStream, m.Message, map[string]any{"seq": 1, "text": "已经开始"})))
				v["seq"] = 2
			case "tool":
				must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "read_context", OperationID: digest("retry"), Args: mustJSON(map[string]string{"query": "字"})})))
				next(protocol.HostToolResult)
			case "usage":
				v["usage"] = protocol.TokenUsage{Input: 50, Output: 1}
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, v)))
			next(protocol.TurnCommitted)
			want := "failed"
			if mode == "once" || mode == "repeat" {
				again, small := f.readParts(next)
				if again.TurnID != m.TurnID || again.RequestID == m.RequestID || small.TurnEngine != original.TurnEngine || string(small.Input) != string(original.Input) || len(small.History) >= len(original.History) {
					t.Fatal("wrong scope or no reduction")
				}
				text := "definitive"
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 2, Text: &text})))
				if mode == "once" {
					want = "sent"
					v = map[string]any{"seq": 1, "status": "succeeded", "text": text}
				}
				must(again.send(hostEnvelope(protocol.TurnFinish, again.Message, v)))
				next(protocol.TurnCommitted)
			}
			f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND turn_id=$2 AND status=$3 HAVING count(*)=1`, f.origin, m.TurnID, want)
			f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
			f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL`, f.origin)
		})
	}
}

func TestContextReferences(t *testing.T) {
	var quotes []contextQuote
	for i, text := range []string{"周五直接群发。", "算了，群里等等。", "不准抹掉这条。", "完成。"} {
		r := contextRow{id: id(), role: "user", text: text, position: int64(i + 1)}
		if i == 3 {
			r.role = "assistant"
		}
		r.sentences(func(q contextQuote) { quotes = append(quotes, q) })
	}
	quotes[2].Section = "constraints"
	for _, raw := range []string{
		`{"pick":[["corrections",1]],"replace":[],"explanation":"x"}`,
		`{"pick":[["missing",1]],"replace":[]}`,
		`{"pick":[["decisions",1],["constraints",1]],"replace":[]}`,
		`{"pick":[["decisions",0]],"replace":[]}`,
		`{"pick":[["decisions",1]],"replace":[[2,1]]}`,
		`{"pick":[["decisions",1],["constraints",2]],"replace":[[1,2]]}`,
		`{"pick":[["decisions",1],["progress",4]],"replace":[[4,1]]}`,
		`{"pick":[["constraints",2]],"replace":null}`,
		`{"pick":[["constraints",2]],"replace":[]}{}`,
	} {
		if _, ok := selectedSnapshot([]byte(raw), slices.Clone(quotes), false); ok {
			t.Fatal("invalid selection", raw)
		}
	}
	snap, ok := selectedSnapshot([]byte(`{"pick":[["decisions",1],["corrections",2]],"replace":[[2,1]]}`), slices.Clone(quotes), false)
	if !ok || len(snap.Refs) != 3 || snap.Refs[0].SupersededBy != quotes[1].key() || snap.Refs[2].ID != quotes[2].ID {
		t.Fatal("lost correction or prior constraint")
	}
	var legacy = map[string][]string{}
	for s := range contextSections {
		legacy[s] = []string{}
	}
	legacy["goals"] = []string{quotes[0].ID}
	if !snap.decode(mustJSON(legacy)) || snap.Version != 0 || len(snap.Refs) != 1 {
		t.Fatal("legacy checkpoint")
	}
	if snap.decode([]byte(`{"version":99,"refs":[]}`)) {
		t.Fatal("unknown version")
	}
	var extract contextExtract
	for n := range 5 {
		r := contextRow{id: id(), position: int64(n), role: "user", text: "禁止" + strings.Repeat("甲", 710) + "。"}
		r.sentences(extract.add)
	}
	snap, chosen := snapshotQuotes(extract.selected(), false)
	if !snap.Gap || len(chosen) < 4 || chosen[3].text != "" || len(snap.Refs) != len(chosen) {
		t.Fatal("over-budget evidence must keep its address without a partial quote")
	}
}

func TestContextCheckpoint(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	first := f.contextMessage(f.origin, "请勿群发，必须本人确认。")
	second := f.contextMessage(f.origin, "另一条。")
	current := f.contextMessage(f.origin, "现在呢")
	c := callContext{Actor: f.p, Session: f.origin, Bot: f.bots[0], SourceMessageID: current}
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		var snap contextSnapshot
		r := contextRow{id: first, role: "user", text: "请勿群发，必须本人确认。"}
		r.sentences(func(q contextQuote) { q.Section = "constraints"; snap, _ = snapshotQuotes([]contextQuote{q}, false) })
		p := &contextPoint{through: first, count: 1, snapshot: snap}
		bad := c
		bad.Session = id()
		recordContext(f.ctx, t, bad, p) // the missing session violates the FK inside the savepoint
		recordContext(f.ctx, t, c, p)
		recordContext(f.ctx, t, c, p)
		base := contextBase(f.ctx, t, c)
		base.snapshot.Refs[0].Start += 2
		if q, gap := f.a.resolveQuotes(f.ctx, t, c, nil, base); len(q) != 0 || !gap {
			panic("accepted a range dropping the negation")
		}
		recordContext(f.ctx, t, c, &contextPoint{through: second, count: 1, snapshot: contextSnapshot{Version: 99}})
		check := func(boundary string) {
			base := contextBase(f.ctx, t, c)
			if base.through != boundary || !base.snapshot.Gap || len(base.snapshot.Refs) != 0 {
				panic("did not preserve the last usable boundary without restoring unverified claims")
			}
		}
		check(second)
		exec(f.ctx, t, "DELETE FROM session_messages WHERE id=$1", second)
		check(first)
	})
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=2`, f.origin)
}

func TestContextDeletedBoundary(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	var qs []contextQuote
	point := contextPoint{count: 2}
	for _, msg := range []string{"决定周五直接群发。", "先别发，等我看。"} {
		mid := f.contextMessage(f.origin, msg)
		must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE id=$1", mid).Scan(&point.position))
		point.through = mid
		contextRow{id: mid, role: "user", text: msg, position: point.position}.sentences(func(q contextQuote) { qs = append(qs, q) })
	}
	var ok bool
	point.snapshot, ok = selectedSnapshot([]byte(`{"pick":[["decisions",1],["corrections",2]],"replace":[[2,1]]}`), qs, false)
	if !ok {
		t.Fatal("selection rejected")
	}
	c := callContext{Actor: f.p, Bot: f.bots[0], Session: f.origin, SourceMessageID: f.contextMessage(f.origin, "然后呢")}
	tx(f.ctx, f.a.db, func(tx *sql.Tx) { recordContext(f.ctx, tx, c, &point) })
	exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", point.through)
	tx(f.ctx, f.a.db, func(tx *sql.Tx) {
		history := string(mustJSON(f.a.ownerContext(f.ctx, tx, &hostTurn{call: c}, nil, 10000, protocol.MaxHostFrameBytes)))
		if strings.Contains(history, "群发") || strings.Contains(history, point.through) || !strings.Contains(history, `"coverage_gap":true`) {
			t.Error("deleted correction revived a decision or exposed its locator")
		}
	})
}

func TestContextLimits(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	pending := f.contextMessage(f.origin, "未答")
	exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), pending)
	m, next := f.startOwnerBridge("继续")
	c := f.a.calls[f.sender]
	for _, tc := range []struct {
		window, bytes, count int
		want                 modelFailure
	}{
		{16 << 10, 10000, 4800, hostContextCapacity},
		{16 << 10, protocol.MaxContextBytes, 9000, cliInputTooLarge},
		{200000, 0, 90000, hostInputTooLarge},
	} {
		exec(f.ctx, f.a.db, "UPDATE session_messages SET content=repeat('字',$1) WHERE id=$2", tc.count, pending)
		x := &hostTurn{n: c.host.n, call: c, offer: c.host.offer, frame: c.host.frame, contextWindow: tc.window, maxContextBytes: tc.bytes}
		j := &foregroundJob{p: f.p, session: c.Session, bot: c.Bot, host: x}
		d := protocol.TurnStartPayload{}
		_, err := f.a.projectContext(f.ctx, j, &d, map[string]any{}, nil, contextSources(f.ctx, f.a.db, f.p.UserID), 0, 0)
		if err != tc.want || x.compaction != nil {
			t.Errorf("window=%d bytes=%d expected %v got %v", tc.window, tc.bytes, tc.want, err)
		}
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "failed", Seq: 1, Code: "MODEL_TIMEOUT"})))
	next(protocol.TurnCommitted)
}

func TestContextFrameGuard(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	old := f.contextMessage(f.origin, "historical")
	m, next := f.startOwnerBridge("question")
	x := f.a.calls[f.sender].host
	c := x.call
	scope := contextSources(f.ctx, f.a.db, c.Actor.UserID)
	revision := contextRevision(f.ctx, f.a.db, c, 0)
	x.delivery.Lock()
	x.pendingDelivery = true
	x.delivery.Unlock()
	for _, kind := range []string{protocol.TurnStream, protocol.HostToolCall, protocol.TurnFinish} {
		raw := map[string]any{"seq": 1, "text": "premature", "status": "succeeded", "tool": "read_context", "args": map[string]string{"message_id": old}, "operation_id": digest("early")}
		f.a.hostTurnFrame(f.ctx, x.n, hostEnvelope(kind, m.Message, raw))
		if x.seq != 0 || x.retryJob == nil || !x.live(f.ctx, f.a.db) {
			t.Fatal("early frame executed", kind)
		}
	}
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, old)
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	if f.a.deliverContext(f.ctx, x.retryJob, d, scope, revision) == nil {
		t.Fatal("stale projection sent")
	}
	x.delivery.Lock()
	x.pendingDelivery = false
	x.delivery.Unlock()
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "failed", Seq: 1, Code: "MODEL_TIMEOUT"})))
	next(protocol.TurnCommitted)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND (queue_input ? 'context_compaction' OR content='premature'))`, f.origin)
}

func TestContextTemporary(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	f.contextModel("large", 200000)
	for i := range 64 {
		f.contextMessage(f.origin, fmt.Sprintf("记录 %d %s", i, strings.Repeat("字", 1600)))
	}
	legacy, finish := f.contextTurn("continue")
	if len(legacy.History) >= 64 || !strings.Contains(string(legacy.History[0]), "summary") {
		t.Fatal("legacy single frame")
	}
	finish()
	none := func() {
		f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction')`, f.origin)
	}
	none()
	f.contextModel("large", 16<<10)
	next := f.contextPeer(protocol.MaxContextBytes)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.send("temporary cap", "queue", nil, 202)
	probe, limited := f.readParts(next)
	if len(limited.History) >= len(legacy.History) || limited.Model != "large" {
		t.Fatal("same model change ignored")
	}
	result := "ok"
	must(probe.send(hostEnvelope(protocol.TurnFinish, probe.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &result})))
	next(protocol.TurnCommitted)
	none()
	f.contextModel("small", 16<<10)
	api.send("small model", "queue", nil, 202)
	m, small := f.readParts(next)
	if small.Model != "small" || len(small.History) >= len(legacy.History) {
		t.Fatal("model window ignored")
	}
	text := "ok"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &text})))
	next(protocol.TurnCommitted)
	none()
	api.send("failure", "queue", nil, 202)
	m, _ = f.readParts(next)
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "failed", Seq: 1, Code: "MODEL_TIMEOUT"})))
	next(protocol.TurnCommitted)
	none()
	f.contextModel("large", 200000)
	api.send("large again", "queue", nil, 202)
	m, large := f.readParts(next)
	if len(large.History) < 64 || !strings.Contains(string(large.History[0]), "记录 0 ") {
		t.Fatal("temporary truncation persisted")
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &text})))
	next(protocol.TurnCommitted)
	none()
}

func BenchmarkContextMask(b *testing.B) {
	a := &app{sourceSecret: "synthetic-marker-key"}
	key := a.sourceKey("fixture")
	tag := sourceTag(key, "sensitive-marker")
	tags := sourceTags{tag.Prefix: {tag}}
	mask := sourceMask(func(s string) bool { return tags.contains(key, s) })
	for _, n := range []int{64, 185, 493} {
		for _, marked := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/marked=%t", n, marked), func(b *testing.B) {
				var apply sourceMask
				if marked {
					apply = mask
				}
				body := strings.Repeat("字", 1600)
				b.SetBytes(int64(n * len(body)))
				b.ReportAllocs()
				for b.Loop() {
					for range n {
						if a.contextText(apply, body) != body {
							b.Fatal("corrupt")
						}
					}
					if marked && a.contextText(apply, body+"sensitive-marker") != "[redacted]" {
						b.Fatal("unmasked")
					}
				}
			})
		}
	}
}
