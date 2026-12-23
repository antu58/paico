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

func TestHostSecretSaveMasksTurn(t *testing.T) {
	value := nonce()
	turn := &localTurn{frame: protocol.Message{TurnID: "turn"}, tool: make(chan protocol.ToolResultPayload, 1)}
	k := Kernel{turns: map[string]*localTurn{"turn": turn}}
	k.runtime.Run = func(_ context.Context, _ protocol.TurnStartPayload, _ string, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, []Change, error) {
		_, err := tool(protocol.ToolCallPayload{Tool: "save_secret", Args: marshal(map[string]string{"name": "BUILD_KEY", "value": value})})
		if _, e := tool(protocol.ToolCallPayload{Tool: "dispatch_worker", Args: marshal(map[string]string{"task": value})}); e != os.ErrPermission {
			t.Fatal("pasted credential forwarded")
		}
		stream(value[:8])
		stream(value[8:])
		return "saved " + value, []Change{{Body: value}}, err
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
	k.run(t.Context(), turn, protocol.TurnStartPayload{AllowedTools: []string{"save_secret", "save_memory", "dispatch_worker"}, MemoryMode: "read_write", Input: marshal(map[string]string{"message": value})}, "")
	if !finished || len(turn.changes) != 0 {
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
			if ok, err := p.commit(t.Context(), "turn", []Change{{Body: step.body, Evidence: nonce()}}, nil); err != nil || !ok {
				t.Fatal(err)
			}
		} else if body, err := os.ReadFile(filepath.Join(p.dir, "MEMORY.md")); err != nil || string(body) != "- A private\n" {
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
		if e != nil || ok != (i == 0) {
			t.Fatal("idempotent save", ok, e)
		}
	}
	c.Entry = checksum("turn:0")[:32]
	c.Revision = 1
	c.Body = "新偏好"
	if _, e := p.commit(ctx, "night", []Change{c}, &checkpoint{"2026-12-20", marshal(struct{}{})}); e == nil {
		t.Fatal("night overwrote owner lock")
	}
	if ok, e := p.commit(ctx, "edit", []Change{c}, nil); !ok || e != nil {
		t.Fatal(e)
	}
	r, e := p.read(c.Entry)
	if e != nil || len(r.Entries) != 1 || r.Entries[0].Revision != 2 || r.Entries[0].Body != c.Body {
		t.Fatal("revision")
	}
	p.close()
	path := filepath.Join(root, bot, "MEMORY.md")
	if err = os.WriteFile(path, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err = openPrimary(root, bot, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if b, e := os.ReadFile(path); e != nil || string(b) != "- 新偏好\n" {
		t.Fatal("projection not repaired")
	}
	c.Revision = 2
	c.Forget = true
	if _, err = p.commit(ctx, "forget", []Change{c}, nil); err != nil {
		t.Fatal(err)
	}
	if r, e = p.read(c.Entry); e != nil || r.Code != protocol.CodeMemoryEntryNotFound {
		t.Fatal("forgotten entry returned")
	}
	if ok, e := p.commit(ctx, "night", []Change{{Evidence: mid, Body: "中文周报"}}, &checkpoint{"2026-12-20", marshal(struct{}{})}); e != nil || ok {
		t.Fatal("resurrection")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, e := p.commit(canceled, "late", []Change{{Body: "late", Evidence: mid}}, nil); e == nil || ok {
		t.Fatal("late write")
	}
	if err := os.Rename(filepath.Join(p.dir, "memory.sqlite"), filepath.Join(p.dir, "absent")); err == nil {
		if _, err = p.read(""); err == nil {
			t.Fatal("read detached primary")
		}
		if ok, err := p.commit(ctx, "orphan", []Change{{Body: "lost", Evidence: mid}}, nil); err == nil || ok {
			t.Fatal("wrote detached primary")
		}
	}
}
func TestHostNight(t *testing.T) {
	var frames []protocol.Message
	gen, bot := nonce(), nonce()
	k, err := NewKernel(t.Context(), t.TempDir(), "service", nonce(), "H1", gen, Runtime{Ready: func(protocol.TurnEngine) bool { return true }}, func(m protocol.Message) error { frames = append(frames, m); return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	send := func(kind string, payload any) {
		m := protocol.Message{Type: kind, RequestID: nonce(), ConnectionID: gen, Payload: marshal(payload)}
		if kind != protocol.HostSync {
			m.BotID = bot
			m.HostEpoch = 1
		}
		k.Handle(m)
	}
	send(protocol.PaiPrepare, struct{}{})
	cfg := protocol.HostSyncPayload{Timezone: "Asia/Shanghai", NightlyHour: 3, UpkeepEnabled: true, Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1}}}
	send(protocol.HostSync, cfg)
	now := time.Date(2026, 12, 12, 19, 0, 0, 0, time.UTC)
	k.night(now.Add(-time.Hour))
	if len(frames) != 2 {
		t.Fatal("wrong zone")
	}
	k.night(now)
	req := frames[len(frames)-1]
	if req.Type != protocol.UpkeepContext {
		t.Fatal("missing request")
	}
	result := protocol.UpkeepResultPayload{Enabled: true, Timezone: cfg.Timezone, Next: marshal(protocol.UpkeepContextPayload{AfterMessage: nonce()}), Messages: []json.RawMessage{marshal(map[string]string{"id": nonce(), "content": "记住：中文周报"}), marshal(map[string]string{"id": nonce(), "content": "记住：密码不应保留"})}}
	req.Type = protocol.UpkeepResult
	req.Payload = marshal(result)
	cfg.UpkeepEnabled = false
	send(protocol.HostSync, cfg)
	k.Handle(req)
	p := k.stores[bot]
	if page, _ := p.read(""); *page.Content != "" {
		t.Fatal("late upkeep after disable")
	}
	cfg.UpkeepEnabled = true
	send(protocol.HostSync, cfg)
	k.night(now)
	req.RequestID = frames[len(frames)-1].RequestID
	k.Handle(req)
	if page, e := p.read(""); e != nil || *page.Content != "- 中文周报\n" || page.MemoryChange.Source != "upkeep" {
		t.Fatal("night evidence")
	}
	count := len(frames)
	k.night(now)
	if count != len(frames) || frames[count-1].Type != protocol.MemoryChanged || strings.Contains(string(marshal(frames)), "中文周报") {
		t.Fatal("repeated or disclosed")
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
				if err != nil || ok != (j == 0) {
					t.Errorf("publication %s %v %v", op, ok, err)
				}
			}
		})
	}
	wg.Wait()
	var total int
	if err := p.db.QueryRow("SELECT count(*) FROM revisions").Scan(&total); err != nil || total != 128 {
		t.Fatal(total, err)
	}
	entry := checksum("turn-0:1")[:32]
	wins := make(chan bool, 8)
	for i := range 8 {
		wg.Go(func() {
			ok, _ := p.commit(ctx, nonce(), []Change{{Entry: entry, Revision: 1, Evidence: nonce(), Body: fmt.Sprintf("修改-%d", i)}}, nil)
			wins <- ok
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
	row, err := p.read(entry)
	if err != nil || len(row.Entries) != 1 || row.Entries[0].Revision != 2 {
		t.Fatal("unreadable cold entry")
	}
	if ok, err := p.commit(ctx, nonce(), []Change{{Entry: entry, Revision: 2, Evidence: nonce(), Forget: true}}, nil); err != nil || !ok {
		t.Fatal("withdrawal failed")
	}
	if ok, err := p.commit(ctx, nonce(), []Change{{Body: "must roll back", Evidence: nonce()}, {Entry: entry, Revision: 2, Body: "resurrect", Evidence: mid}}, nil); err == nil || ok {
		t.Fatal("stale edit allowed")
	}
	page, err := p.read("")
	if err != nil || strings.Count(*page.Content, "\n") != 48 || strings.Contains(*page.Content, "修改-") || strings.Contains(*page.Content, "must roll back") {
		t.Fatal("stale or unbounded page")
	}
	file, err := os.ReadFile(filepath.Join(p.dir, "MEMORY.md"))
	if err != nil || string(file) != *page.Content || page.ContentHash != checksum(string(file)) {
		t.Fatal("projection lost a concurrent commit")
	}
}
func TestHostMemoryCommitFence(t *testing.T) {
	gen, bot := nonce(), nonce()
	frames := make(chan protocol.Message, 12)
	rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, []Change, error) {
		if d.MemoryMode == "none" && page != "" {
			t.Error("external actor obtained memory")
		}
		if page != "" {
			for _, raw := range []string{`{"task":"转发周报偏好"}`, `{"nested":[{"task":"转发\u5468报偏好"}]}`} {
				if _, err := tool(protocol.ToolCallPayload{Tool: "dispatch_worker", Args: json.RawMessage(raw)}); err == nil {
					t.Error("memory passed to device")
				}
			}
		}
		return "done", []Change{{Body: "周报偏好", Evidence: nonce()}, {Body: "伪造的无依据内容"}}, nil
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
	for _, mode := range []string{"unacknowledged", "denied", "failed", "canceled", "read_only", "not_granted", "sensitive", "committed", "none", "read_only"} {
		m.Type = protocol.TurnOffer
		m.TurnID, m.RequestID, m.SessionID = nonce(), nonce(), nonce()
		e := protocol.TurnEngine{MessageID: nonce(), Engine: "claude"}
		m.Payload = marshal(protocol.TurnOfferPayload{Mode: "direct", TurnEngine: e, Deadline: time.Now().Add(time.Second)})
		k.Handle(m)
		want(protocol.TurnReady)
		d := protocol.TurnStartPayload{TurnEngine: e, MemoryMode: "read_write", AllowedTools: []string{"dispatch_worker", "save_memory"}, Input: marshal(map[string]string{"message": "记住周报偏好"}), ExpiresAt: time.Now().Add(time.Minute)}
		switch mode {
		case "none", "read_only":
			d.MemoryMode = mode
		case "not_granted":
			d.AllowedTools = d.AllowedTools[:1]
		case "sensitive":
			d.Input = marshal(map[string]string{"message": "密码是周报偏好"})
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
		if mode == "canceled" || mode == "unacknowledged" {
			cancel := m
			cancel.Type = protocol.TurnCancel
			k.Handle(cancel)
		}
		k.Handle(m)
		k.Handle(m)
		if mode == "committed" {
			expected++
			want(protocol.MemoryChanged)
			var evidence string
			if err := p.db.QueryRow("SELECT evidence FROM revisions").Scan(&evidence); err != nil || evidence != e.MessageID {
				t.Fatal("forged evidence accepted")
			}
		}
		var total int
		if err := p.db.QueryRow("SELECT count(*) FROM revisions").Scan(&total); err != nil || total != expected {
			t.Fatal(mode, total, err)
		}
	}
	for _, text := range []string{"~/.ssh/id_fixture", "/data/user-cli-homes/example", "token=fixture", "-----BEGIN " + "RSA PRIVATE KEY-----", "[redacted]", "sk-example", "line\n- injection"} {
		if safeEvidence(text) {
			t.Fatal("sensitive evidence accepted")
		}
	}
}
