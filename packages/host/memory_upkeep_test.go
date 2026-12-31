package host

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestMemoryUpkeepIndex(t *testing.T) {
	p := memoryFixture(t, 1000)
	op := nonce()
	long := "长规则\n" + strings.Repeat("文", 900)
	if _, err := p.commit(t.Context(), op, []Change{{Body: "同日短规则", Evidence: nonce()}, {Body: long, Evidence: nonce()}, {Body: "短规则\n不可忽略", Evidence: nonce()}}, nil); err != nil {
		t.Fatal(err)
	}
	a, page, err := p.beginMemory(nonce(), nonce(), nil)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := parseFacts(page)
	if err != nil || len(facts) < 3 || facts[0].id != memoryEntryID(op, 2) || facts[1].id != memoryEntryID(op, 1) || facts[2].id != memoryEntryID(op, 0) {
		t.Error("reloaded cold fact lost its position among same-day hot facts")
	}
	if !strings.Contains(page, "短规则（有续行，按 ID 读全文）") || !strings.Contains(page, "长规则（有续行，按 ID 读全文）") || strings.Contains(page, "不可忽略") || len(page) > hotLimit {
		t.Error("missing continuation cue or unbounded index")
	}
	r := a.tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"entry_id": memoryEntryID(op, 1)})})
	if !r.OK || !bytes.Contains(r.Result, []byte(cold)) || !bytes.Contains(r.Result, []byte(strings.Repeat("文", 900))) {
		t.Fatal("cold original lost")
	}
}

func TestMemoryUpkeepOpenFailure(t *testing.T) {
	bot, gen, turn := nonce(), nonce(), nonce()
	k, err := NewKernel(t.Context(), t.TempDir(), "local", "user", "node", gen, Runtime{}, func(protocol.Message) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	cfg := protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1}}}
	k.Handle(protocol.Message{Type: protocol.HostSync, ConnectionID: gen, RequestID: nonce(), Payload: marshal(cfg)})
	if !strings.Contains(logs.String(), "bot_id="+bot) || strings.Contains(logs.String(), k.root) {
		t.Error("missing or unsafe primary open diagnostic")
	}
	logs.Reset()
	p := memoryFixture(t, 0)
	const private = "私有损坏内容"
	if err := p.atomic(hot, private); err != nil {
		t.Fatal(err)
	}
	m := protocol.Message{BotID: bot, TurnID: turn, RequestID: nonce()}
	k.startRuntime(&localTurn{frame: m, cancel: func() {}}, p, protocol.TurnStartPayload{MemoryMode: "read_write"})
	if s := logs.String(); !strings.Contains(s, "bot_id="+bot) || !strings.Contains(s, "turn_id="+turn) || strings.Contains(s, private) || strings.Contains(s, p.dir) {
		t.Error("missing or unsafe turn open diagnostic")
	}
}

func TestMemoryUpkeepMetadata(t *testing.T) {
	gen, bot := nonce(), nonce()
	requests := 0
	rt := Runtime{Run: func(context.Context, protocol.TurnStartPayload, string, *protocol.TokenUsage, func(string), func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		panic("unexpected inference")
	}}
	k, err := NewKernel(t.Context(), t.TempDir(), "local", "user", "node", gen, rt, func(m protocol.Message) error {
		if m.Type == protocol.UpkeepContext {
			requests++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	cfg := protocol.HostSyncPayload{Timezone: "UTC", Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1, SetupAttempt: nonce()}}}
	sync := func() {
		k.Handle(protocol.Message{Type: protocol.HostSync, RequestID: nonce(), ConnectionID: gen, Payload: marshal(cfg)})
	}
	sync()
	p := k.stores[bot]
	good, err := p.meta()
	if err != nil {
		t.Fatal(err)
	}
	save := func(s string) {
		if err := p.atomic(stateFile, s); err != nil {
			t.Fatal(err)
		}
	}
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	cfg.UpkeepEnabled = true
	done := good
	done.Last = "9999-12-31"
	save(string(marshal(done)))
	sync()
	if requests != 0 || logs.Len() != 0 {
		t.Fatal("normal nightly skip was treated as failure")
	}
	const private = "private-invalid-state"
	save(private)
	sync()
	k.night(time.Now())
	sync()
	if s := logs.String(); requests != 0 || strings.Count(s, "bot_id="+bot) != 1 || !strings.Contains(s, "reason=invalid") || strings.Contains(s, private) || strings.Contains(s, p.dir) {
		t.Fatal("missing, repeated or unsafe metadata diagnostic")
	}
	save(string(marshal(good)))
	k.night(time.Now())
	if requests != 1 {
		t.Fatal("diagnostic delayed recovery")
	}
}

func TestMemoryInvalidate(t *testing.T) {
	state, bot, gen := t.TempDir(), nonce(), nonce()
	frames := make(chan protocol.Message, 8)
	started := make(chan context.Context, 1)
	rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(ctx context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		r, err := tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(map[string]string{"fact": "未确认的整理"})})
		if err != nil || !r.OK {
			t.Error("staging failed", r.Code, err)
		}
		started <- ctx
		<-ctx.Done()
		return "late success", nil
	}}
	k, err := NewKernel(t.Context(), state, "local", "user", "node", gen, rt, func(m protocol.Message) error { frames <- m; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	sync := protocol.Message{Type: protocol.HostSync, RequestID: nonce(), ConnectionID: gen}
	cfg := protocol.HostSyncPayload{Timezone: "UTC", Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1, SetupAttempt: nonce()}}}
	sync.Payload = marshal(cfg)
	k.Handle(sync)
	<-frames
	p := k.stores[bot]
	if _, err := p.commit(t.Context(), nonce(), []Change{{Body: "短约定", Evidence: nonce()}, {Body: strings.Repeat("长", 1000), Evidence: nonce()}}, nil); err != nil {
		t.Fatal(err)
	}
	before, err := p.loadView()
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpkeepEnabled = true
	sync.Payload = marshal(cfg)
	k.Handle(sync)
	<-frames
	result := <-frames
	result.Type = protocol.UpkeepResult
	result.Payload = marshal(protocol.UpkeepResultPayload{Enabled: true, Timezone: "UTC", Chat: &protocol.TurnEngine{}, Messages: []json.RawMessage{marshal(map[string]string{"id": nonce(), "content": "整理"})}, Next: marshal(protocol.UpkeepContextPayload{AfterMessage: nonce()})})
	cancel := protocol.Message{Type: protocol.HostInvalidate, RequestID: nonce(), ConnectionID: gen, BotID: bot, SessionID: nonce()}
	k.Handle(cancel)
	k.Handle(result)
	if k.ActiveTurns(false) != 0 {
		t.Fatal("late context restarted canceled upkeep")
	}
	k.night(time.Now())
	result.RequestID = (<-frames).RequestID
	k.Handle(result)
	select {
	case ctx := <-started:
		wrong := cancel
		wrong.BotID = nonce()
		k.Handle(wrong)
		if ctx.Err() != nil {
			t.Fatal("another Pai canceled this run")
		}
		k.Handle(cancel)
		if ctx.Err() == nil || k.ActiveTurns(false) != 0 {
			t.Fatal("in-flight upkeep survived invalidation")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("upkeep did not start")
	}
	k.Close()
	reopened, err := openPrimary(k.root, bot, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	after, err := reopened.loadView()
	if err != nil || after.page != before.page || after.archive != before.archive || after.meta.Last != "" || after.meta.Cursor != before.meta.Cursor || after.meta.Change == nil || *after.meta.Change != *before.meta.Change || len(frames) != 0 {
		t.Fatal("invalidation changed committed memory or advanced a cursor", err)
	}
}

func TestMemoryReconcile(t *testing.T) {
	const rule = "部门周报，结论先行；金额保留两位小数。"
	const variant = "部门周报, 结论先行; 金额保留两位小数"
	const paraphrase = "部门周报先给结论，金额写到小数点后两位。"
	p := memoryFixture(t, 0)
	commit := func(night *checkpoint, changes ...Change) protocol.MemoryChangedPayload {
		t.Helper()
		for i := range changes {
			changes[i].Evidence = nonce()
		}
		net, err := p.commit(t.Context(), nonce(), changes, night)
		if err != nil {
			t.Fatal(err)
		}
		if net == nil {
			return protocol.MemoryChangedPayload{}
		}
		return *net
	}
	if got := commit(nil, Change{Body: rule, Locked: true}, Change{Body: variant},
		Change{Body: "部门周报，结论不能先行；金额保留两位小数。"},
		Change{Body: "部门周报，结论先行；金额保留三位小数。"},
		Change{Body: "客户周报，结论先行；金额保留两位小数。"},
		Change{Body: "单位 MB"}, Change{Body: "单位 Mb"}, Change{Body: "限额 10²"}, Change{Body: "限额 102"},
		Change{Body: "两行\n标题"}, Change{Body: "两行 标题"}, Change{Body: paraphrase}); got.Added != 11 {
		t.Errorf("expected only formatting variants to collapse, got %d facts", got.Added)
	}
	v, err := p.loadView()
	if err != nil {
		t.Fatal(err)
	}
	locked, other := v.facts[len(v.facts)-1].id, v.facts[0].id
	night := &checkpoint{"2026-01-10", marshal(protocol.UpkeepContextPayload{})}
	a, _, err := p.beginMemory(nonce(), nonce(), night)
	if err != nil {
		t.Fatal(err)
	}
	replace := func(id, body string) protocol.ToolResultPayload {
		return a.tool(protocol.ToolCallPayload{Tool: "forget_fact", Args: marshal(map[string]string{"entry_id": id, "replacement": body})})
	}
	if replace(locked, paraphrase).OK || !replace(other, rule).OK {
		t.Fatal("locked rule changed or replacement of the redundant rule failed")
	}
	if got := commit(night, a.changes...); got != (protocol.MemoryChangedPayload{Removed: 1}) {
		t.Fatalf("a replacement equal to an existing rule must merge: %+v", got)
	}
	requireForgotten(t, p, other)
	if text, v := committedFact(t, p, locked); text != rule || !v.Locked || v.Revision != 1 {
		t.Fatal("merged into a locked rule by overwriting it")
	}
	night.day = "2026-01-11"
	for _, c := range []Change{{Body: paraphrase}, {Body: "2026-01-11 | " + paraphrase + " | 复核", Journal: true}} {
		c.Evidence = nonce()
		if _, err := p.commit(t.Context(), nonce(), []Change{c}, night); err != errForgotten {
			t.Fatal("superseded text replayed", err)
		}
	}

	// Reproduce an old primary, including a duplicate ahead of a locked fact.
	old := fact{"m_abcdef", "2026-01-01", variant}
	page, _ := p.load(hot)
	if err := p.atomic(hot, old.line()+page); err != nil {
		t.Fatal(err)
	}
	if got := commit(night); got.Removed != 1 {
		t.Errorf("upkeep left duplicate facts behind: %+v", got)
	}
	night.day = "2026-01-12"
	if got := commit(night); got != (protocol.MemoryChangedPayload{}) {
		t.Fatal("maintenance did not converge")
	}
	requireForgotten(t, p, old.id)
	a = testMemoryTurn(t, p)
	if !replace(locked, variant).OK || commit(nil, a.changes...).Edited != 1 {
		t.Fatal("explicit punctuation correction was ignored")
	}
	if text, v := committedFact(t, p, locked); text != variant || !v.Locked || v.Revision != 2 {
		t.Fatal("correction must preserve the ID and lock")
	}
	if got := commit(nil, Change{Entry: locked, Revision: 2, Body: "月报改为中文"}); got.Edited != 1 {
		t.Fatal("cross-topic correction was not an in-place edit")
	}
	night.day = "2026-01-13"
	if _, err := p.commit(t.Context(), nonce(), []Change{{Body: variant, Evidence: nonce()}}, night); err != errForgotten {
		t.Fatal("older variant revived", err)
	}
	// Before punctuation folding, only this digest survived a withdrawal.
	const legacy = "旧条目, 有句号。"
	deleted, err := p.load(tomb)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.atomic(tomb, deleted+"m_123abc "+checksum(legacy)+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.commit(t.Context(), nonce(), []Change{{Body: legacy, Evidence: nonce()}}, night); err != errForgotten {
		t.Fatal("legacy tombstone ignored", err)
	}
}

func TestMemoryArchive(t *testing.T) {
	p := memoryFixture(t, 0)
	a := testMemoryTurn(t, p)
	body := "报告细则\n" + strings.Repeat("内容", 500) + "中段校验\n尾码"
	for _, text := range []string{"短规则", body} {
		if r := a.tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(map[string]string{"fact": text})}); !r.OK {
			t.Fatal(r.Code)
		}
	}
	find := func(key, value, path, want string) string {
		t.Helper()
		r := a.tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{key: value})})
		var hits []struct {
			ID         string `json:"entry_id"`
			Text, Path string
		}
		if !r.OK || json.Unmarshal(r.Result, &hits) != nil || len(hits) != 1 || hits[0].Text != want || hits[0].Path != path {
			t.Fatal("wrong location or incomplete fact", path, r.Code)
		}
		return hits[0].ID
	}
	id := find("query", "中段校验 尾码", cold, body)
	find("query", "短规则", hot, "短规则")
	if _, err := p.commit(t.Context(), a.operation, a.changes, nil); err != nil {
		t.Fatal(err)
	}
	a = testMemoryTurn(t, p)
	find("entry_id", id, cold, body)
	if page, err := p.load(hot); err != nil || strings.Contains(page, id) || !strings.Contains(page, "短规则") {
		t.Fatal("long detail occupied the hot page or displaced a short rule")
	}
	if r := a.tool(protocol.ToolCallPayload{Tool: "forget_fact", Args: marshal(map[string]string{"entry_id": id})}); !r.OK {
		t.Fatal(r.Code)
	}
	if _, err := p.commit(t.Context(), a.operation, a.changes, nil); err != nil {
		t.Fatal(err)
	}
	requireForgotten(t, p, id)
	if s, err := p.load(tomb); err != nil || !strings.Contains(s, id+" ") || strings.Contains(s, "尾码") {
		t.Fatal("missing or unsafe withdrawal")
	}
}

func TestMemoryUpkeepNet(t *testing.T) {
	p := memoryFixture(t, 0)
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	night := &checkpoint{"2026-01-15", json.RawMessage(`{"after_message":"first","after_message_at":"2026-01-15T00:00:00Z"}`)}
	entry := Change{Journal: true, Evidence: nonce(), Body: "2026-01-15 | T-122 | 私有进度"}
	net, err := p.commit(t.Context(), nonce(), []Change{entry}, night)
	m, load := p.meta()
	if err != nil || load != nil || m.Last != night.day || m.Cursor.AfterMessageAt.IsZero() || m.Change != nil || net != nil {
		t.Error("journal-only commit moved the watermark or reported a change", err, load)
	}
	if !strings.Contains(logs.String(), "long_term=0 journal=1") || strings.Contains(logs.String(), "私有进度") {
		t.Error("missing or unsafe journal counters")
	}
	night.day = "2026-01-16"
	night.next = json.RawMessage(`{"after_message":"second"}`) // Older Core.
	change := Change{Evidence: nonce(), Body: "记忆探针"}
	net, err = p.commit(t.Context(), nonce(), []Change{change, entry}, night)
	m, load = p.meta()
	if err != nil || load != nil || m.Change == nil || m.Cursor.AfterMessage != "second" || !m.Cursor.AfterMessageAt.IsZero() || net == nil || net.Added != 1 || !strings.Contains(logs.String(), "long_term=1 journal=0 added=1 edited=0 removed=0 skipped=1") || strings.Contains(logs.String(), change.Body) {
		t.Error("long-term update missing or diagnostics exposed content", err, load)
	}
	night.day = "2026-01-17"
	entry.Body = "2026-01-17 | T-122 | 今日进度"
	net, err = p.commit(t.Context(), nonce(), []Change{entry}, night)
	after, load := p.meta()
	if err != nil || load != nil || net != nil || after.Change == nil || m.Change == nil || *after.Change != *m.Change {
		t.Error("journal changed existing timestamp", err, load)
	}
}
