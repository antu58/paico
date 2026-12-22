package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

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
