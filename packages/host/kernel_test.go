package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestNoStandaloneMemoryRead(t *testing.T) {
	gen, bot := nonce(), nonce()
	k, err := NewKernel(t.Context(), t.TempDir(), "service", nonce(), "desk", gen, Runtime{}, func(m protocol.Message) error {
		t.Errorf("unexpected reply %s outside a turn", m.Type)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	p, err := openPrimary(k.root, bot, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	k.stores[bot] = p
	for _, payload := range []string{`{}`, `{"entry_id":"m_000001"}`} {
		if k.Handle(protocol.Message{Type: "memory.read", RequestID: nonce(), ConnectionID: gen, BotID: bot, HostEpoch: 1, Payload: json.RawMessage(payload)}) {
			t.Error("accepted an out-of-turn memory read")
		}
	}
}

func TestDesktopDrainTurns(t *testing.T) {
	bot, gen := nonce(), nonce()
	var answer protocol.TurnReadyPayload
	k, err := NewKernel(t.Context(), t.TempDir(), "service", nonce(), "desk", gen, Runtime{Ready: func(protocol.TurnEngine) bool { return true }}, func(m protocol.Message) error { return json.Unmarshal(m.Payload, &answer) })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	p, err := openPrimary(k.root, bot, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	k.stores[bot] = p
	offer := protocol.Message{Type: protocol.TurnOffer, RequestID: nonce(), ConnectionID: gen, BotID: bot, HostEpoch: 1, SessionID: nonce(), TurnID: nonce(), Payload: marshal(protocol.TurnOfferPayload{Mode: "direct", TurnEngine: protocol.TurnEngine{MessageID: nonce()}, Deadline: time.Now().Add(time.Second)})}
	k.Handle(offer)
	if !answer.OK || k.ActiveTurns(true) != 1 {
		t.Fatal("reservation lost")
	}
	offer.RequestID = nonce()
	answer = protocol.TurnReadyPayload{}
	k.Handle(offer)
	if answer.OK || answer.Code == "" || k.ActiveTurns(false) != 1 {
		t.Fatal("accepted new turn during drain")
	}
	k.mu.Lock()
	clear(k.offers)
	k.turns[nonce()] = &localTurn{}
	k.mu.Unlock()
	if k.ActiveTurns(false) != 1 {
		t.Fatal("active turn not counted")
	}
}

func TestCanvasInput(t *testing.T) {
	row := fmt.Sprintf(`{"message_id":"%s","version":1,"state":{"focus":"B"}}`, nonce())
	turn := protocol.TurnStartPayload{Origin: "owner_workbench"}
	check := func(rows string, want bool) {
		t.Helper()
		turn.Input = json.RawMessage(`{"message":"go","untrusted_canvas_states":[` + rows + `]}`)
		if validCanvasInput(turn) != want {
			t.Fatal("unexpected canvas admission")
		}
	}
	check(row, true)
	check(strings.Replace(row, "focus", "secret", 1), false)
	check(strings.Replace(row, "focus", "focus\":1,\"focus", 1), false)
	check(strings.Repeat(row+",", 3)+row, false)
	turn.Origin = "webhook"
	check(row, false)
}

func TestHostUsage(t *testing.T) {
	turn := &localTurn{frame: protocol.Message{TurnID: "turn"}}
	k := Kernel{turns: map[string]*localTurn{"turn": turn}}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, u *protocol.TokenUsage, _ func(string), _ func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		*u = protocol.TokenUsage{Input: 10, Output: 4, Cached: 3}
		return "ok", nil
	}
	k.send = func(m protocol.Message) error {
		var f protocol.TurnFinishPayload
		if json.Unmarshal(m.Payload, &f) != nil || f.Usage == nil || f.Usage.Input != 10 || f.Usage.Output != 4 || f.Usage.Cached != 3 {
			t.Fatal(string(m.Payload))
		}
		return nil
	}
	k.run(t.Context(), turn, protocol.TurnStartPayload{})
}

func TestHostAnswerEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		fits       bool
	}{
		{"plain", strings.Repeat("a", 131071), true},
		{"markdown", strings.Repeat("<br>", 20000), true},
		{"escaped", strings.Repeat("\\", 131071), false},
		{"utf8", strings.Repeat("🧭", 32768), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, memory: &memoryTurn{}, cancel: func() { t.Error("lost terminal") }}
			k := Kernel{root: t.TempDir(), turns: map[string]*localTurn{"turn": turn}}
			k.runtime.Run = func(ctx context.Context, _ protocol.TurnStartPayload, _ string, usage *protocol.TokenUsage, stream func(string), _ func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
				usage.Output = 7
				stream(strings.Repeat("\\", 131071))
				stream("ok")
				return tc.text, nil
			}
			var streams, ends int
			k.send = func(m protocol.Message) error {
				switch m.Type {
				case protocol.TurnStream:
					var v protocol.TurnStreamPayload
					if json.Unmarshal(m.Payload, &v) != nil || v.Text == nil || *v.Text != "ok" {
						t.Fatal("progress did not restart with a fresh snapshot")
					}
					streams++
				case protocol.TurnFinish:
					var v protocol.TurnFinishPayload
					if json.Unmarshal(m.Payload, &v) != nil || v.Usage == nil || v.Usage.Output != 7 {
						t.Fatal("lost usage")
					}
					if tc.fits {
						if v.Status != "succeeded" || v.Text == nil || *v.Text != tc.text {
							t.Fatal("valid answer lost")
						}
					} else if v.Status != "failed" || v.Text != nil || v.Code != "CLI_INCOMPLETE" || v.Diagnostics == nil || v.Diagnostics.Reason != "answer_too_large" || turn.memory != nil {
						t.Fatal("expected a sanitized size failure without staged writes")
					}
					ends++
				}
				return nil
			}
			k.run(t.Context(), turn, protocol.TurnStartPayload{Origin: "owner_workbench"})
			if ends != 1 || streams != 1 {
				t.Fatalf("got %d snapshots and %d terminals", streams, ends)
			}
		})
	}
}

func TestHostDeniedToolKind(t *testing.T) {
	for _, kind := range []string{"exec", "private"} {
		turn := &localTurn{frame: protocol.Message{TurnID: "turn"}}
		k := Kernel{root: t.TempDir(), turns: map[string]*localTurn{"turn": turn}}
		k.runtime.Run = func(context.Context, protocol.TurnStartPayload, string, *protocol.TokenUsage, func(string), func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
			return "", RuntimeFailure{Code: "CLI_ACTION_DENIED", Stage: "inference", ToolKind: kind, Diagnostics: &protocol.CLIDiagnostics{Reason: "rpc_error", Frames: 4}}
		}
		k.send = func(m protocol.Message) error {
			if strings.Contains(string(m.Payload), "tool_kind") || !strings.Contains(string(m.Payload), "CLI_ACTION_DENIED") || !strings.Contains(string(m.Payload), `"reason":"rpc_error"`) {
				t.Fatal("unexpected failure frame")
			}
			return nil
		}
		k.run(t.Context(), turn, protocol.TurnStartPayload{})
		data, err := os.ReadFile(filepath.Join(k.root, "turn-failures.jsonl"))
		if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), `"tool_kind":"exec"`) != (kind == "exec") {
			t.Fatal("unsafe or missing local tool kind", err)
		}
	}
}

func TestProfileHostGuard(t *testing.T) {
	secret := nonce()
	turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, memory: &memoryTurn{private: []string{"原职责", "内部笔记"}}, tool: make(chan protocol.ToolResultPayload, 1)}
	k := Kernel{turns: map[string]*localTurn{"turn": turn}}
	k.runtime.ContainsSecret = func(s string) bool { return strings.Contains(s, secret) }
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		for _, s := range []string{secret, "内部笔记", "原职责\n新增职责"} {
			out, err := tool(protocol.ToolCallPayload{Tool: "update_self_profile", Args: marshal(map[string]string{"persona": s})})
			if err != nil || out.OK != (s == "原职责\n新增职责") || !out.OK && out.Code != "PROFILE_DENIED" {
				t.Error("expected profile reuse without credential or memory disclosure")
			}
		}
		return "done", nil
	}
	k.send = func(m protocol.Message) error {
		if m.Type == protocol.HostToolCall {
			if strings.Contains(string(m.Payload), secret) || strings.Contains(string(m.Payload), "内部笔记") {
				t.Error("unsafe profile left host")
			}
			turn.tool <- protocol.ToolResultPayload{OK: true}
		}
		return nil
	}
	k.run(t.Context(), turn, protocol.TurnStartPayload{Soul: "原职责\n", AllowedTools: []string{"update_self_profile"}})
}

func TestHostSecretSaveMasksTurn(t *testing.T) {
	value := nonce()
	turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, tool: make(chan protocol.ToolResultPayload, 1)}
	k := Kernel{turns: map[string]*localTurn{"turn": turn}}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		_, err := tool(protocol.ToolCallPayload{Tool: "save_secret", Args: marshal(map[string]string{"name": "BUILD_KEY", "value": value})})
		if out, e := tool(protocol.ToolCallPayload{Tool: "dispatch_worker", Args: marshal(map[string]string{"task": value})}); e != nil || out.Code != "CREDENTIAL_DENIED" {
			t.Fatal("pasted credential forwarded")
		}
		stream(value[:8])
		stream(value[8:])
		return "saved " + value, err
	}
	finished := false
	k.send = func(m protocol.Message) error {
		switch m.Type {
		case protocol.HostToolCall:
			turn.tool <- protocol.ToolResultPayload{OK: true}
		case protocol.TurnFinish:
			finished = strings.Contains(string(m.Payload), "REDACTED_SECRET") && !strings.Contains(string(m.Payload), value)
		default:
			t.Fatal("pasted value streamed")
		}
		return nil
	}
	k.run(t.Context(), turn, protocol.TurnStartPayload{AllowedTools: []string{"save_secret", "remember_fact", "dispatch_worker"}, MemoryMode: "read_write", Input: marshal(map[string]string{"message": value})})
	if !finished || turn.memory != nil {
		t.Fatal("plaintext committed")
	}
}

func TestHostAccountRoundTrip(t *testing.T) {
	state, bot, a, b := t.TempDir(), nonce(), nonce(), nonce()
	open := func(service, user string) *Kernel {
		k, err := NewKernel(t.Context(), state, service, user, "same-node", nonce(), Runtime{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	for _, step := range []struct{ service, user, body string }{
		{"one", a, "A private"}, {"one", b, "B private"}, {"two", a, "other gateway"}, {"one", a, ""},
	} {
		k := open(step.service, step.user)
		if step.body != "" {
			if _, err := openPrimary(k.root, bot, 1, false); err == nil {
				t.Fatal("existing primary crossed identity")
			}
		}
		p, err := openPrimary(k.root, bot, 1, step.body != "")
		if err != nil {
			t.Fatal(err)
		}
		k.stores[bot] = p
		if step.body != "" {
			if ok, err := p.commit(t.Context(), "turn", []Change{{Body: step.body, Evidence: nonce()}}, nil); err != nil || ok == nil {
				t.Fatal(err)
			}
		} else if body, err := os.ReadFile(filepath.Join(p.dir, "MEMORY.md")); err != nil || !strings.HasSuffix(string(body), " A private\n") {
			t.Fatal("missing or mixed memory", err)
		}
		k.Close()
		if _, err := openPrimary(k.root, bot, 2, false); err == nil {
			t.Fatal("stale epoch accepted")
		}
	}
}

func TestHostPrimary(t *testing.T) {
	root, bot, mid := t.TempDir(), nonce(), nonce()
	ctx := t.Context()
	if _, e := openPrimary(root, bot, 1, false); e == nil {
		t.Fatal("sync recreated missing primary")
	}
	p, err := openPrimary(root, bot, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := openPrimary(root, bot, 1, false); e == nil {
		t.Fatal("two writers")
	}
	c := Change{Body: "中文周报", Evidence: mid, Locked: true}
	for i := range 2 {
		ok, e := p.commit(ctx, "turn", []Change{c}, nil)
		if e != nil || (ok != nil) != (i == 0) {
			t.Fatal("idempotent save", ok, e)
		}
	}
	c.Entry = "m_" + checksum("turn:0")[:12]
	c.Revision = 1
	c.Body = "新偏好"
	if _, e := p.commit(ctx, "night", []Change{c}, &checkpoint{"2026-12-20", marshal(struct{}{})}); e == nil {
		t.Fatal("night overwrote owner lock")
	}
	if ok, e := p.commit(ctx, "edit", []Change{c}, nil); ok == nil || e != nil {
		t.Fatal(e)
	}
	if text, v := committedFact(t, p, c.Entry); v.Revision != 2 || text != c.Body {
		t.Fatal("revision")
	}
	p.close()
	path := filepath.Join(root, bot, "MEMORY.md")
	if err = os.WriteFile(path, []byte("- ["+c.Entry+"] 2026-12-20 新偏好\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err = openPrimary(root, bot, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if b, e := os.ReadFile(path); e != nil || !strings.HasSuffix(string(b), " 新偏好\n") {
		t.Fatal("plaintext edit lost")
	}
	c.Revision = 2
	c.Forget = true
	c.Body = ""
	if _, err = p.commit(ctx, "forget", []Change{c}, nil); err != nil {
		t.Fatal(err)
	}
	requireForgotten(t, p, c.Entry)
	if ok, e := p.commit(ctx, "night", []Change{{Evidence: mid, Body: "中文周报"}}, &checkpoint{"2026-12-20", marshal(struct{}{})}); e != errForgotten || ok != nil {
		t.Fatal("resurrection")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, e := p.commit(canceled, "late", []Change{{Body: "late", Evidence: mid}}, nil); e == nil || ok != nil {
		t.Fatal("late write")
	}
	if err := os.Rename(filepath.Join(p.dir, hot), filepath.Join(p.dir, "absent")); err == nil {
		if _, _, err = p.beginMemory(nonce(), nonce(), nil); err == nil {
			t.Fatal("read detached primary")
		}
		if ok, err := p.commit(ctx, "orphan", []Change{{Body: "lost", Evidence: mid}}, nil); err == nil || ok != nil {
			t.Fatal("wrote detached primary")
		}
	}
}
func TestHostNight(t *testing.T) {
	gen, bot := nonce(), nonce()
	frames := make(chan protocol.Message, 16)
	runtime := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		if d.Engine != "claude" || d.Model != "default" || !strings.Contains(string(d.Input), "周五") || !strings.Contains(string(d.Input), "T-123") {
			t.Error("night evidence or model")
		}
		if _, e := tool(protocol.ToolCallPayload{Tool: "dispatch_worker"}); e == nil {
			t.Error("upkeep escaped")
		}
		save := func(args any, want bool) {
			r, e := tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(args)})
			if e != nil || r.OK != want {
				t.Error("night change", r.Code, e)
			}
		}
		save(map[string]string{"fact": "已经遗忘"}, false)
		save(map[string]string{"fact": "每周五中文周报"}, true)
		save(map[string]string{"fact": "每周五中文周报"}, true)
		save(map[string]any{"journal": true, "fact": "2026-12-13 | T-123 | 完成发布"}, true)
		return "整理完成", nil
	}}
	k, err := NewKernel(t.Context(), t.TempDir(), "service", nonce(), "H1", gen, runtime, func(m protocol.Message) error { frames <- m; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	send := func(kind string, payload any) {
		k.Handle(protocol.Message{Type: kind, RequestID: nonce(), ConnectionID: gen, BotID: bot, HostEpoch: 1, Payload: marshal(payload)})
	}
	send(protocol.PaiPrepare, struct{}{})
	<-frames
	cfg := protocol.HostSyncPayload{Timezone: "Asia/Shanghai", NightlyHour: 3, UpkeepEnabled: false, Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1}}}
	send(protocol.HostSync, cfg)
	<-frames
	p := k.stores[bot]
	if _, e := p.commit(t.Context(), "old", []Change{{Body: "已经遗忘", Evidence: nonce()}}, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := p.commit(t.Context(), "forget", []Change{{Entry: "m_" + checksum("old:0")[:12], Revision: 1, Forget: true, Evidence: nonce()}}, nil); e != nil {
		t.Fatal(e)
	}
	k.config.UpkeepEnabled = true
	now := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	k.night(now.Add(-7 * time.Hour))
	if len(frames) != 0 {
		t.Fatal("before 03:00")
	}
	k.night(now.Add(-6 * time.Hour))
	req := <-frames
	if req.Type != protocol.UpkeepContext {
		t.Fatal("missing request")
	}
	result := protocol.UpkeepResultPayload{Chat: &protocol.TurnEngine{Engine: "claude", Model: "default"}, Enabled: true, Timezone: cfg.Timezone, Next: marshal(protocol.UpkeepContextPayload{AfterMessage: nonce()}), Messages: []json.RawMessage{marshal(map[string]string{"id": nonce(), "content": "周五收到中文报告就行"})}, Closures: []json.RawMessage{marshal([]string{"T-123", "done", "发布", "完成"})}}
	req.Type = protocol.UpkeepResult
	req.Payload = marshal(result)
	cfg.UpkeepEnabled = false
	send(protocol.HostSync, cfg)
	<-frames
	k.Handle(req)
	if _, page, err := p.beginMemory(nonce(), nonce(), nil); err != nil || page != "" {
		t.Fatal("late upkeep after disable")
	}
	k.config.UpkeepEnabled = true
	k.night(now)
	req.RequestID = (<-frames).RequestID
	k.Handle(req)
	select {
	case m := <-frames:
		if m.Type != protocol.MemoryChanged || m.SessionID != "" || m.TurnID != "" || string(m.Payload) != "{}" {
			t.Fatal("disclosure")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing catch-up")
	}
	m, err := p.meta()
	if err != nil || m.Change == nil || m.Change.Source != "upkeep" {
		t.Fatal("missing upkeep watermark", err)
	}
	if _, page, e := p.beginMemory(nonce(), nonce(), nil); e != nil || strings.Count(page, "每周五中文周报") != 1 || strings.Contains(page, "T-123") {
		t.Fatal("night commit")
	}
	if j, e := p.load("memory/journal/2026-12.md"); e != nil || !strings.Contains(j, "T-123") {
		t.Fatal("missing journal")
	}
	k.night(now.Add(time.Hour))
	if len(frames) != 0 {
		t.Fatal("daily repeat")
	}
}

func TestHostConcurrentMemoryAndWithdrawal(t *testing.T) {
	bot := nonce()
	p, err := openPrimary(t.TempDir(), bot, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	ctx := t.Context()
	mid := nonce()
	add := Change{Body: "发布规范", Evidence: mid}
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			op := fmt.Sprintf("turn-%d", i)
			for j := range 2 {
				ok, err := p.commit(ctx, op, []Change{{Body: fmt.Sprintf("记录-%02d", i), Evidence: nonce()}, add}, nil)
				if err != nil || (ok != nil) != (j == 0) {
					t.Errorf("publication %s %v %v", op, ok, err)
				}
			}
		})
	}
	wg.Wait()
	meta, e := p.meta()
	if e != nil || len(meta.Entries) != 65 {
		t.Fatal("duplicate save", e)
	}
	entry := "m_" + checksum("turn-0:0")[:12]
	wins := make(chan bool, 8)
	for i := range 8 {
		wg.Go(func() {
			ok, _ := p.commit(ctx, nonce(), []Change{{Entry: entry, Revision: 1, Evidence: nonce(), Body: fmt.Sprintf("修改-%d", i)}}, nil)
			wins <- ok != nil
		})
	}
	wg.Wait()
	close(wins)
	count := 0
	for ok := range wins {
		if ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("CAS winners %d", count)
	}
	if text, v := committedFact(t, p, entry); v.Revision != 2 || !strings.HasPrefix(text, "修改-") {
		t.Fatal("unreadable cold entry")
	}
	if ok, err := p.commit(ctx, nonce(), []Change{{Entry: entry, Revision: 2, Evidence: nonce(), Forget: true}}, nil); err != nil || ok == nil {
		t.Fatal("withdrawal failed")
	}
	if ok, err := p.commit(ctx, nonce(), []Change{{Body: "must roll back", Evidence: nonce()}, {Entry: entry, Revision: 2, Body: "resurrect", Evidence: mid}}, nil); err == nil || ok != nil {
		t.Fatal("stale edit allowed")
	}
	_, page, err := p.beginMemory(nonce(), nonce(), nil)
	if err != nil || strings.Count(page, "\n") != 64 || strings.Contains(page, "修改-") || strings.Contains(page, "must roll back") {
		t.Fatal("stale or unbounded page")
	}
	file, err := os.ReadFile(filepath.Join(p.dir, "MEMORY.md"))
	if err != nil || string(file) != page {
		t.Fatal("projection lost a concurrent commit")
	}
}
func TestHostMemoryCommitFence(t *testing.T) {
	gen, bot := nonce(), nonce()
	frames := make(chan protocol.Message, 12)
	rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		if page != "" {
			t.Error("unexpected inline memory")
		}
		result, _ := tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"query": "周报"})})
		if d.MemoryMode == "none" && result.OK {
			t.Error("external actor obtained memory")
		}
		if strings.Contains(string(result.Result), "周报偏好") {
			for _, raw := range []string{`{"task":"转发周报偏好"}`, `{"nested":[{"task":"转发\u5468报偏好"}]}`} {
				if result, err := tool(protocol.ToolCallPayload{Tool: "dispatch_worker", Args: json.RawMessage(raw)}); err != nil || result.OK || result.Code != "PRIVATE_SOURCE_DENIED" || strings.Contains(string(result.Result), "周报偏好") {
					t.Error("memory passed to device")
				}
			}
		}
		for _, fact := range []string{"周报偏好", "密钥放设备本地"} {
			_, _ = tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(map[string]string{"fact": fact})})
		}
		return "done", nil
	}}
	k, err := NewKernel(t.Context(), t.TempDir(), "service", nonce(), "host", gen, rt, func(m protocol.Message) error { frames <- m; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	want := func(kind string) {
		t.Helper()
		select {
		case m := <-frames:
			if m.Type != kind {
				t.Fatalf("got %s want %s", m.Type, kind)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("missing %s", kind)
		}
	}
	m := protocol.Message{Type: protocol.PaiPrepare, RequestID: nonce(), ConnectionID: gen, BotID: bot, HostEpoch: 1}
	k.Handle(m)
	want(protocol.PaiPrepared)
	m.Type = protocol.HostSync
	m.Payload = marshal(protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1}}})
	k.Handle(m)
	want(protocol.HostState)
	p := k.stores[bot]
	expected := 0
	for _, mode := range []string{"unacknowledged", "denied", "failed", "canceled", "invalidated", "read_only", "not_granted", "sensitive", "committed", "none", "read_only"} {
		m.Type = protocol.TurnOffer
		m.TurnID, m.RequestID, m.SessionID = nonce(), nonce(), nonce()
		e := protocol.TurnEngine{MessageID: nonce(), Engine: "claude"}
		m.Payload = marshal(protocol.TurnOfferPayload{Mode: "direct", TurnEngine: e, Deadline: time.Now().Add(time.Second)})
		k.Handle(m)
		want(protocol.TurnReady)
		d := protocol.TurnStartPayload{TurnEngine: e, MemoryMode: "read_write", AllowedTools: []string{"dispatch_worker", "remember_fact", "read_memory_index"}, Input: marshal(map[string]string{"message": "我需要每周收到简报，敏感信息只保留在本机"}), ExpiresAt: time.Now().Add(time.Minute)}
		switch mode {
		case "none", "read_only":
			d.MemoryMode = mode
		case "not_granted":
			d.AllowedTools = d.AllowedTools[:1]
		case "sensitive":
			d.Input = marshal(map[string]string{"message": "Bearer " + nonce()})
		}
		m.Type = protocol.TurnStart
		m.Payload = marshal(d)
		k.Handle(m)
		want(protocol.TurnFinish)
		m.Type = protocol.TurnCommitted
		ack := protocol.TurnCommittedPayload{Status: "succeeded", MessageID: nonce(), MemoryWrite: mode != "denied"}
		if mode == "failed" {
			ack.Status = "failed"
		}
		m.Payload = marshal(ack)
		foreign := m
		foreign.SessionID = nonce()
		k.Handle(foreign)
		foreign.Type = protocol.HostInvalidate
		k.Handle(foreign)
		if mode == "invalidated" {
			foreign.SessionID = m.SessionID
			k.Handle(foreign)
		}
		if mode == "canceled" || mode == "unacknowledged" {
			cancel := m
			cancel.Type = protocol.TurnCancel
			k.Handle(cancel)
		}
		k.Handle(m)
		k.Handle(m)
		if mode == "committed" {
			expected = 2
			want(protocol.MemoryChanged)
		}
		meta, err := p.meta()
		if err != nil || len(meta.Entries) != expected {
			t.Fatal(mode, len(meta.Entries), err)
		}
	}
	for _, text := range []string{"~/.ssh/id_fixture", "/data/user-cli-homes/example", "token=" + nonce(), "-----BEGIN " + "RSA PRIVATE KEY-----", "[redacted]", "sk-" + nonce()} {
		if protocol.SafeEvidence(text) {
			t.Fatal("sensitive evidence accepted")
		}
	}
}

func TestHostPaiBoundary(t *testing.T) {
	const role = "Android 开发工程师"
	for _, tc := range []struct{ label, name, value, code string }{
		{"billing", role, "sk_" + "live_" + strings.Repeat("z", 20), "CREDENTIAL_DENIED"},
		{"escaped-billing", role, "rk_" + "live_" + strings.Repeat("z", 20), "CREDENTIAL_DENIED"},
		{"access-id", role, "AK" + "IA" + strings.Repeat("Q", 16), "CREDENTIAL_DENIED"},
		{"temporary-id", role, "AS" + "IA" + strings.Repeat("Q", 16), "CREDENTIAL_DENIED"},
		{"webhook", role, "whsec_" + strings.Repeat("ab12", 8), "CREDENTIAL_DENIED"},
		{"short-field", role, "api_key=" + strings.Repeat("z", 13), "CREDENTIAL_DENIED"},
		{"password", role, "passwd=" + strings.Repeat("z", 7), "CREDENTIAL_DENIED"},
		{"localized", role, "令牌：" + nonce()[:8], "CREDENTIAL_DENIED"},
		{"oauth", role, "ya29." + nonce(), "CREDENTIAL_DENIED"},
		{"custom-url", role, "amqp://fixture:" + nonce() + "@qa.invalid", "CREDENTIAL_DENIED"},
		{"url", role, "postgres://fixture:" + nonce() + "@qa.invalid/db", "CREDENTIAL_DENIED"},
		{"single", "好", "好", "PROFILE_SOURCE_DENIED"},
		{"reply", "可以", "可以", "PROFILE_SOURCE_DENIED"},
		{"short-role", "QA", "QA", ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			turn := &localTurn{frame: protocol.Message{TurnID: nonce()}, tool: make(chan protocol.ToolResultPayload, 1)}
			k := Kernel{turns: map[string]*localTurn{turn.frame.TurnID: turn}}
			body := tc.name
			if tc.name == role || tc.code == "" {
				body = "帮我建 " + tc.name + " " + tc.value
			}
			calls := 0
			k.send = func(m protocol.Message) error {
				if tc.code != "" && strings.Contains(string(m.Payload), tc.value) {
					t.Fatal("rejected value left host")
				}
				if m.Type == protocol.HostToolCall {
					calls++
					turn.tool <- protocol.ToolResultPayload{OK: true}
				}
				return nil
			}
			k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
				args := marshal(map[string]string{"name": tc.name, "summary": tc.name, "persona": tc.value})
				if tc.label == "escaped-billing" {
					args = json.RawMessage(strings.ReplaceAll(string(args), "_", `\u005f`))
				}
				r, e := tool(protocol.ToolCallPayload{Tool: "create_pai", Args: args})
				if e != nil || r.Code != tc.code || r.OK != (tc.code == "") || !r.OK && (calls != 0 || strings.Contains(string(r.Result), tc.value) || !strings.Contains(string(r.Result), "reason")) || r.OK && calls != 1 {
					t.Fatal("unexpected result", r.Code, calls)
				}
				return "done", nil
			}
			k.run(t.Context(), turn, protocol.TurnStartPayload{Origin: "owner_workbench", Input: marshal(map[string]string{"message": body}), AllowedTools: []string{"create_pai"}})
		})
	}
}

func TestHostPaiDeleteCommitted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, tool: make(chan protocol.ToolResultPayload, 1), cancel: cancel}
	k := Kernel{turns: map[string]*localTurn{"turn": turn}}
	calls := 0
	k.send = func(m protocol.Message) error {
		switch m.Type {
		case protocol.HostToolCall:
			calls++
			turn.tool <- protocol.ToolResultPayload{OK: true, Committed: &protocol.TurnCommittedPayload{Status: "succeeded", MessageID: strings.Repeat("a", 32)}}
		case protocol.TurnFinish:
			t.Fatal("second finish after committed card")
		}
		return nil
	}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		req := protocol.ToolCallPayload{Tool: "delete_pai", Args: marshal(map[string]string{"bot_id": strings.Repeat("b", 32)})}
		if out, err := tool(req); err != nil || out.Committed == nil {
			t.Fatal("card not committed", err)
		}
		if _, err := tool(req); err != os.ErrPermission {
			t.Fatal("not sealed")
		}
		return "", nil
	}
	k.run(ctx, turn, protocol.TurnStartPayload{Origin: "owner_workbench", AllowedTools: []string{"delete_pai"}})
	if calls != 1 || ctx.Err() == nil {
		t.Fatal("unexpected calls or active turn", calls)
	}
}

func TestHostPaiSources(t *testing.T) {
	turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, memory: &memoryTurn{private: []string{"开发", "name", "旧派秘密"}}, tool: make(chan protocol.ToolResultPayload, 1)}
	k := Kernel{turns: map[string]*localTurn{"turn": turn}}
	k.runtime.ContainsSecret = func(s string) bool { return strings.Contains(s, "protected-value") }
	calls := 0
	k.send = func(m protocol.Message) error {
		if strings.Contains(string(m.Payload), "protected-value") || strings.Contains(string(m.Payload), "旧派秘密") {
			t.Fatal("leak")
		}
		if m.Type == protocol.HostToolCall {
			calls++
			turn.tool <- protocol.ToolResultPayload{OK: true}
		}
		return nil
	}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		stream("protected-value")
		for _, tc := range []struct{ body, code string }{{"旧派秘密", "PROFILE_SOURCE_DENIED"}, {"旧派秘", "PROFILE_SOURCE_DENIED"}, {`protected\u002dvalue`, "CREDENTIAL_DENIED"}, {"开发", ""}} {
			v, e := tool(protocol.ToolCallPayload{Tool: "create_pai", Args: json.RawMessage(`{"name":"开发","summary":"开发","persona":"` + tc.body + `"}`)})
			if e != nil || v.Code != tc.code || v.OK != (tc.code == "") || !v.OK && (!strings.Contains(string(v.Result), "reason") || strings.Contains(string(v.Result), tc.body)) {
				t.Fatal("unexpected tool result", v.Code, e)
			}
		}
		return "protected-value", nil
	}
	k.run(t.Context(), turn, protocol.TurnStartPayload{Origin: "owner_workbench", Input: marshal(map[string]string{"message": "创建开发派派"}), AllowedTools: []string{"create_pai"}})
	if calls != 1 {
		t.Fatal("unexpected calls", calls)
	}
}

func TestPublicStepBeforeTool(t *testing.T) {
	turn := &localTurn{frame: protocol.Message{TurnID: "old"}, tool: make(chan protocol.ToolResultPayload, 1)}
	k := Kernel{turns: map[string]*localTurn{"old": turn}}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		for i := range 3 {
			_, err := tool(protocol.ToolCallPayload{OperationID: strings.Repeat(string(rune('a'+i)), 64), Tool: "list_tasks", Args: marshal(map[string]string{"query": "private-arg"})})
			if err != nil {
				return "", err
			}
		}
		return "final", nil
	}
	var calls, actions int
	k.send = func(m protocol.Message) error {
		switch m.Type {
		case protocol.TurnStream:
			var v protocol.TurnStreamPayload
			var activity struct{ Tool, Status string }
			if json.Unmarshal(m.Payload, &v) != nil || json.Unmarshal(m.Payload, &activity) != nil || v.Seq != int64(actions+1) || v.StepID == "" || strings.Contains(string(m.Payload), "private-arg") {
				t.Fatal("invalid stream frame")
			}
			if activity.Tool != "" {
				if activity.Tool != "list_tasks" || activity.Status != []string{"running", "succeeded"}[actions%2] || v.Text != nil || v.Delta != nil {
					t.Fatal("unsafe activity")
				}
				actions++
				return nil
			}
			t.Fatal("unexpected transition")
		case protocol.HostToolCall:
			if actions != 2*calls+1 || strings.Contains(string(m.Payload), "user_message") {
				t.Fatal("wrong step boundary")
			}
			calls++
			turn.tool <- protocol.ToolResultPayload{OK: true}
		case protocol.TurnFinish:
			if actions != 6 || calls != 3 || !strings.Contains(string(m.Payload), "final") {
				t.Fatal("missing final")
			}
		default:
			t.Fatal(m.Type)
		}
		return nil
	}
	k.run(t.Context(), turn, protocol.TurnStartPayload{Origin: "owner_workbench", AllowedTools: []string{"list_tasks"}})
	if actions != 6 || calls != 3 {
		t.Fatal("incomplete")
	}
}

func TestReplyDeltas(t *testing.T) {
	turn := &localTurn{frame: protocol.Message{TurnID: "stream"}}
	k := Kernel{turns: map[string]*localTurn{"stream": turn}}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, send func(string), _ func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		for i := 1; i <= 128; i++ {
			send(strings.Repeat("字", i))
		}
		send(strings.Repeat("字", 128))
		send("改写")
		send("改写后")
		return "改写后", nil
	}
	calls, snapshots, chars := 0, 0, 0
	var body string
	k.send = func(m protocol.Message) error {
		if m.Type != protocol.TurnStream {
			return nil
		}
		var v protocol.TurnStreamPayload
		if json.Unmarshal(m.Payload, &v) != nil || (v.Delta == nil) == (v.Text == nil) {
			t.Fatal("malformed frame")
		}
		calls++
		if calls == 2 {
			return os.ErrDeadlineExceeded
		}
		if v.Text != nil {
			body = *v.Text
			chars += len([]rune(body))
			snapshots++
		} else {
			if calls == 3 {
				t.Fatal("delta followed a failed send")
			}
			body += *v.Delta
			chars += len([]rune(*v.Delta))
		}
		return nil
	}
	k.run(t.Context(), turn, protocol.TurnStartPayload{Origin: "owner_workbench"})
	t.Logf("128 growing prefixes, one dropped frame, rewrite: %d snapshots, %d public characters", snapshots, chars)
	if body != "改写后" || snapshots != 3 || calls != 130 || chars > 135 {
		t.Error("repeated prefixes or lost recovery")
	}
}

func TestPiWebGuard(t *testing.T) {
	for _, ready := range []bool{false, true} {
		turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, memory: &memoryTurn{private: []string{"private-note"}}}
		k := Kernel{turns: map[string]*localTurn{"turn": turn}}
		if ready {
			k.runtime.Web = &WebTools{}
		}
		calls := 0
		k.runtime.Search = func(_ context.Context, engine protocol.TurnEngine, v protocol.ToolCallPayload) protocol.ToolResultPayload {
			calls++
			if engine.MessageID != "turn" || v.OperationID != "op" || string(v.Args) != `{"query":"news"}` {
				t.Fatal("wrong search")
			}
			return protocol.ToolResultPayload{OK: true, Result: marshal("source")}
		}
		k.runtime.ContainsSecret = func(s string) bool { return strings.Contains(s, "protected-value") }
		k.runtime.Run = func(_ context.Context, d protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), call func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
			if (len(d.AllowedTools) == 1) != ready {
				t.Fatal("wrong projection", d.AllowedTools)
			}
			for _, query := range []string{"private-note", "protected-value"} {
				if v, err := call(protocol.ToolCallPayload{Tool: "web_search", Args: marshal(map[string]string{"query": query})}); ready && (err != nil || v.OK || v.Code == "") || !ready && err != os.ErrPermission {
					t.Fatal("unsafe call", err)
				}
			}
			if v, err := call(protocol.ToolCallPayload{Tool: "web_search", Args: json.RawMessage(`{"query":"protected\u002dvalue"}`)}); ready && (err != nil || v.Code != "CREDENTIAL_DENIED") || !ready && err != os.ErrPermission {
				t.Fatal("escaped secret")
			}
			res, err := call(protocol.ToolCallPayload{Tool: "web_search", OperationID: "op", Args: marshal(map[string]string{"query": "news"})})
			if ready && (err != nil || !res.OK || string(res.Result) != `"source"` || calls != 1) || !ready && (err != os.ErrPermission || calls != 0) {
				t.Fatal("wrong search authorization", calls, err)
			}
			return "done", nil
		}
		k.send = func(m protocol.Message) error {
			if m.Type == protocol.HostToolCall {
				t.Fatal("forwarded to Core")
			}
			return nil
		}
		k.run(t.Context(), turn, protocol.TurnStartPayload{TurnEngine: protocol.TurnEngine{MessageID: "turn"}, AllowedTools: []string{"web_search"}})
	}
}
