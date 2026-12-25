package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/runtime/bot-runtime/actions"
)

func TestHostMemoryFiles(t *testing.T) {
	state, bot := t.TempDir(), nonce()
	root := hostRoot(state, "service", "user", "node")
	if err := InitializePrimary(state, "service", "user", "node", bot, 1, "派派负责周报"); err != nil {
		t.Fatal(err)
	}
	if err := InitializePrimary(state, "service", "user", "node", bot, 1, "wrong"); err == nil {
		t.Fatal("reinitialized live primary")
	}
	p, err := openPrimary(root, bot, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		body, e := p.load(name)
		if e != nil || strings.Count(body, "\n") != 8 || !strings.Contains(body, "suggest_topic_split") || !strings.Contains(body, "memory.remember") {
			t.Fatal("template missing", name)
		}
		if err := p.atomic(name, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.syncAgents(); err != nil {
		t.Fatal(err)
	}
	rules, _ := p.load("AGENTS.md")
	if other, _ := p.load("CLAUDE.md"); !strings.Contains(rules, "pais.list") || other != rules {
		t.Fatal("template not restored")
	}
	if st, e := os.Stat(p.dir); e != nil || st.Mode().Perm()&0077 != 0 {
		t.Fatal("private primary", e)
	}
	for _, name := range []string{hot, cold, tomb, soul, ".snapshots", "memory/journal"} {
		if _, e := p.root.Stat(name); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := p.root.Stat("memory.sqlite"); !os.IsNotExist(e) {
		t.Fatal("unexpected database")
	}
	store, err := devicesecrets.New(state, "service", "user", "node")
	if err != nil {
		t.Fatal(err)
	}
	literal := nonce()
	req := protocol.SecretRequest{Method: "PUT", Name: "REPORT_AUTH"}
	if req.Seal(store.PublicKey(), []byte(literal)) != nil || store.Reply(protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &req}).Error != "" {
		t.Fatal("device secret fixture")
	}
	p.unsafe = store.ContainsValue
	local := func() *memoryTurn {
		page, err := p.read("")
		if err != nil {
			t.Fatal(err)
		}
		return newMemoryTurn(p, nonce(), nonce(), *page.Content, nil)
	}
	commit := func(a *memoryTurn) {
		t.Helper()
		if ok, e := p.commit(t.Context(), a.operation, a.changes, nil); ok == nil || e != nil {
			t.Fatal("commit", e)
		}
	}
	call := func(a *memoryTurn, tool string, args any, want bool) string {
		t.Helper()
		r := a.tool(protocol.ToolCallPayload{Tool: tool, Args: marshal(args)})
		if r.OK != want {
			t.Fatal("unexpected tool result", tool, r.Code)
		}
		return string(r.Result)
	}
	a := local()
	for _, s := range []string{literal, "sk-" + nonce(), "Bearer " + nonce(), "password=" + nonce(), "-----BEGIN " + "OPENSSH PRIVATE KEY-----", "bad\n- injection"} {
		call(a, "remember_fact", map[string]string{"fact": s}, false)
	}
	for _, s := range []string{"记住：密钥放设备本地", "token 和 secret 只保存代号", "密码由本人保管"} {
		call(a, "remember_fact", map[string]string{"fact": s}, true)
	}
	for _, name := range []string{"write", "edit"} {
		call(a, name, map[string]string{"path": hot, "body": "overwrite"}, false)
	}
	commit(a)
	if err := p.atomic("memory/背景.md", "报告包含部署变更"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(call(local(), "read_memory_index", map[string]string{"query": "部署"}, true), "背景.md") {
		t.Fatal("note search")
	}
	if !strings.Contains(call(local(), "read_memory_index", map[string]string{"path": soul}, true), "派派负责周报") {
		t.Fatal("role")
	}
	outside := filepath.Join(state, "outside.md")
	if err = os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(p.dir, "memory", "link.md")); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(outside, filepath.Join(p.dir, "memory", "hard.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside.md", outside, "memory/../../outside.md", "memory/link.md", "memory/hard.md", tomb, stateFile, ".snapshots/x.md", "memory\\..\\outside.md", "memory/ARCHIVE.md"} {
		call(a, "read_memory_index", map[string]string{"path": name}, false)
	}
	if data, e := os.ReadFile(outside); e != nil || string(data) != "private" {
		t.Fatal("sandbox escape")
	}
	before, _ := p.load(hot)
	a = local()
	call(a, "remember_fact", map[string]string{"path": hot, "fact": "overwrite"}, false)
	facts, _ := parseFacts(before)
	id := facts[0].id
	update := map[string]string{"entry_id": id, "replacement": "密码存设备本地"}
	b := local()
	call(a, "forget_fact", map[string]any{"entry_id": id, "replacement": nil}, false)
	call(a, "forget_fact", update, true)
	call(b, "forget_fact", update, true)
	commit(a)
	if ok, e := p.commit(t.Context(), b.operation, b.changes, nil); ok != nil || e != errConflict {
		t.Fatal("stale edit", e)
	}
	snaps, e := os.ReadDir(filepath.Join(p.dir, ".snapshots"))
	if e != nil || len(snaps) < 1 {
		t.Fatal(e)
	}
	restored, e := p.load(".snapshots/" + snaps[len(snaps)-1].Name())
	if e != nil || restored != before {
		t.Fatal("missing preimage")
	}
	a = local()
	call(a, "forget_fact", map[string]string{"entry_id": id, "replacement": facts[0].body}, true)
	commit(a)
	if got, _ := p.load(hot); got != before {
		t.Fatal("snapshot restore")
	}
	for i := 0; i < 24; i++ {
		if _, e = p.commit(t.Context(), nonce(), []Change{{Body: fmt.Sprintf("%02d %s", i, strings.Repeat("综", 600)), Evidence: nonce()}}, nil); e != nil {
			t.Fatal(e)
		}
	}
	snaps, _ = os.ReadDir(filepath.Join(p.dir, ".snapshots"))
	if len(snaps) != 10 {
		t.Fatal("snapshot rotation")
	}
	archive, _ := p.load(cold)
	if page, _ := p.load(hot); len(page) > hotLimit || strings.Contains(page, id) || !strings.Contains(archive, id) {
		t.Fatal("archive cap")
	}
	if row, e := p.read(id); e != nil || len(row.Entries) != 1 || row.Entries[0].Body != facts[0].body {
		t.Fatal("cold read")
	}
	a = local()
	if !strings.Contains(call(a, "read_memory_index", map[string]string{"entry_id": id}, true), cold) {
		t.Fatal("cold lookup")
	}
	call(a, "forget_fact", map[string]string{"entry_id": id}, true)
	commit(a)
	for _, name := range []string{hot, cold, tomb} {
		data, _ := p.load(name)
		if strings.Contains(data, facts[0].body) || strings.Contains(data, id) != (name == tomb) {
			t.Fatal("withdrawal", name)
		}
	}
	call(local(), "remember_fact", map[string]string{"fact": facts[0].body}, false)
	p.close()
	if e = RemovePrimary(state, "service", "user", "node", bot, 2); e == nil {
		t.Fatal("epoch")
	}
	if e = RemovePrimary(state, "service", "user", "node", bot, 1); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(p.dir); !os.IsNotExist(e) {
		t.Fatal("cleanup")
	}
}

func TestHostMemoryTools(t *testing.T) {
	for mode, n := range map[string]int{"none": 0, "read_only": 1, "read_write": 3} {
		d := protocol.TurnStartPayload{MemoryMode: mode, AllowedTools: []string{"read_memory_index", "remember_fact", "forget_fact"}}
		memoryTools(&d)
		if len(d.AllowedTools) != n || (n > 0) != strings.Contains(d.MemoryRules, "SOUL.md") {
			t.Fatal(mode, d.AllowedTools)
		}
	}
}

func TestHostMemoryNet(t *testing.T) {
	p, err := openPrimary(t.TempDir(), nonce(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	run := func(want protocol.MemoryChangedPayload, fn func(func(string, map[string]string), []fact)) {
		t.Helper()
		page, _ := p.load(hot)
		facts, _ := parseFacts(page)
		turn := newMemoryTurn(p, nonce(), nonce(), page, nil)
		fn(func(tool string, args map[string]string) {
			t.Helper()
			if _, err := turn.apply(protocol.ToolCallPayload{Tool: tool, Args: marshal(args)}); err != nil {
				t.Fatal(err)
			}
		}, facts)
		got, err := p.commit(t.Context(), turn.operation, turn.changes, nil)
		if err != nil || got == nil && want != (protocol.MemoryChangedPayload{}) || got != nil && *got != want {
			t.Fatal(got, want, err)
		}
	}
	run(protocol.MemoryChangedPayload{Added: 2}, func(call func(string, map[string]string), _ []fact) {
		for _, s := range []string{"weekly", "weekly", "English"} {
			call("remember_fact", map[string]string{"fact": s})
		}
	})
	run(protocol.MemoryChangedPayload{Added: 1, Edited: 1, Removed: 1}, func(call func(string, map[string]string), facts []fact) {
		for _, s := range []string{"French", "Chinese", "Chinese"} {
			call("forget_fact", map[string]string{"entry_id": facts[0].id, "replacement": s})
		}
		call("forget_fact", map[string]string{"entry_id": facts[1].id})
		call("remember_fact", map[string]string{"fact": "daily"})
	})
	run(protocol.MemoryChangedPayload{}, func(call func(string, map[string]string), facts []fact) {
		for _, s := range []string{"monthly", "Chinese"} {
			call("forget_fact", map[string]string{"entry_id": facts[1].id, "replacement": s})
		}
		call("remember_fact", map[string]string{"fact": "daily"})
	})
}

func TestHostLegacyMemory(t *testing.T) {
	root, bot := t.TempDir(), nonce()
	dir := filepath.Join(root, bot)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "memory.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE identity(bot TEXT,epoch INTEGER,cursor TEXT,night TEXT);
 CREATE TABLE revisions(seq INTEGER PRIMARY KEY,entry TEXT,revision INTEGER,body TEXT,locked BOOLEAN,tombstone BOOLEAN,source TEXT,at TEXT);
 INSERT INTO identity VALUES(?,1,'{}','2026-12-21')`, bot); err != nil {
		t.Fatal(err)
	}
	key, withdrawn := nonce(), nonce()
	for _, v := range []struct {
		id       string
		revision int
		body     string
		deleted  bool
	}{{key, 1, "old", false}, {key, 2, "current", false}, {withdrawn, 1, "obsolete", false}, {withdrawn, 2, "", true}} {
		if _, err = db.Exec("INSERT INTO revisions(entry,revision,body,locked,tombstone,source,at) VALUES(?,?,?,1,?,'chat',?)", v.id, v.revision, v.body, v.deleted, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		p, e := openPrimary(root, bot, 1, false)
		if e != nil {
			t.Fatal(e)
		}
		r, e := p.read(key)
		if e != nil || len(r.Entries) != 1 || r.Entries[0].Revision != 2 || !r.Entries[0].OwnerLocked || r.Entries[0].Body != "current" {
			t.Fatal("lossy migration")
		}
		if page, _ := p.load(hot); strings.Count(page, "\n") != 1 || !strings.Contains(page, key) {
			t.Fatal("latest facts only")
		}
		if _, e = p.root.Stat("memory.sqlite.migrated.bak"); e != nil {
			t.Fatal(e)
		}
		if _, e = p.root.Stat("memory.sqlite"); !os.IsNotExist(e) {
			t.Fatal("legacy db live")
		}
		if _, _, e = p.plan(nonce(), []Change{{Body: "old", Evidence: nonce()}}, nil); e != errForgotten {
			t.Fatal("lost legacy correction")
		}
		if _, e = p.commit(t.Context(), nonce(), []Change{{Body: "obsolete", Evidence: nonce()}}, nil); e != errForgotten {
			t.Fatal("lost withdrawal")
		}
		p.close()
	}
}

func TestContextPrefix(t *testing.T) {
	k := Kernel{}
	d := protocol.TurnStartPayload{BotID: nonce(), SessionID: nonce(), Origin: "owner_workbench", TurnEngine: protocol.TurnEngine{Engine: "pi-agent"}, MemoryMode: "read_only"}
	check := func(page string, want int) {
		t.Helper()
		k.freezeMemory(&d, page)
		if d.MemoryDeltaBytes != want {
			t.Fatalf("delta=%d want=%d", d.MemoryDeltaBytes, want)
		}
	}
	check("base", 0)
	check("新增\nbase", len("新增\n"))
	check("edited", 0)
	check("second-edited", 7)
	d.Engine = "agy"
	check("third-second-edited", 0)
	d.History = []json.RawMessage{json.RawMessage(`{"role":"summary","sections":{}}`)}
	check("next-third-second-edited", 0)
	k.invalidate(d.BotID, d.SessionID)
	check("after-next-third-second-edited", 0)
	check("", 0)
}

func TestContextAnchors(t *testing.T) {
	state, bot, session := t.TempDir(), nonce(), nonce()
	for i, engine := range []string{"pi-agent", "agy", "codex"} {
		gen := nonce()
		frames := make(chan protocol.Message, 2)
		var wantPage, wantSoul string
		wantUsage := protocol.TokenUsage{Input: 20, Cached: 5, Output: 7}
		rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(_ context.Context, d protocol.TurnStartPayload, page string, usage *protocol.TokenUsage, _ func(string), _ func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
			*usage = wantUsage
			if strings.Count(d.MemoryRules, actions.Agents) != 1 || d.Soul != wantSoul || page != wantPage || page == "" || len(d.AllowedTools) != 0 || len(d.History) != 1 || strings.Contains(string(d.History[0]), wantSoul) {
				t.Errorf("%s: stale, missing or duplicated anchors or new grants", engine)
			}
			return "done", nil
		}}
		k, err := NewKernel(t.Context(), state, "service", "user", "node", gen, rt, func(m protocol.Message) error { frames <- m; return nil })
		if err != nil {
			t.Fatal(err)
		}
		p, err := openPrimary(k.root, bot, 1, i == 0)
		if err != nil {
			t.Fatal(err)
		}
		k.stores[bot] = p
		wantSoul = "role-" + engine
		if err = p.atomic(soul, wantSoul); err != nil {
			t.Fatal(err)
		}
		if _, err = p.commit(t.Context(), nonce(), []Change{{Body: "committed-" + engine, Evidence: nonce()}}, nil); err != nil {
			t.Fatal(err)
		}
		wantPage, err = p.load(hot)
		if err != nil || !strings.Contains(wantPage, engine) {
			t.Fatal("missing fixture")
		}
		e := protocol.TurnEngine{Engine: engine, MessageID: nonce()}
		m := protocol.Message{Type: protocol.TurnOffer, RequestID: nonce(), ConnectionID: gen, BotID: bot, HostEpoch: 1, SessionID: session, TurnID: nonce(), Payload: marshal(protocol.TurnOfferPayload{Mode: "direct", TurnEngine: e, Deadline: time.Now().Add(time.Second)})}
		k.Handle(m)
		<-frames
		m.Type = protocol.TurnStart
		m.Payload = marshal(protocol.TurnStartPayload{TurnEngine: e, Origin: "owner_workbench", MemoryMode: "read_only", MemoryRules: "untrusted", Soul: "stale", History: []json.RawMessage{json.RawMessage(`{"role":"summary","content":"prior"}`)}, Input: marshal(map[string]string{"message": "continue"}), ExpiresAt: time.Now().Add(time.Minute)})
		k.Handle(m)
		var end protocol.TurnFinishPayload
		if f := <-frames; f.Type != protocol.TurnFinish || json.Unmarshal(f.Payload, &end) != nil || end.Status != "succeeded" || end.Usage == nil || *end.Usage != wantUsage {
			t.Fatal("missing completion or incorrect usage")
		}
		k.Close()
	}
}

func TestHostMemorySessionDeltas(t *testing.T) {
	gen, bot, session := nonce(), nonce(), nonce()
	frames := make(chan protocol.Message, 8)
	pages := make(chan string, 1)
	rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(_ context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		if !strings.Contains(d.MemoryRules, "SOUL.md") || d.Soul == "" {
			t.Error("missing fixed rules")
		}
		pages <- page
		var input map[string]string
		json.Unmarshal(d.Input, &input)
		if input["op"] != "" {
			name := input["op"]
			delete(input, "op")
			delete(input, "message")
			r, e := tool(protocol.ToolCallPayload{Tool: name, Args: marshal(input)})
			if e != nil || !r.OK {
				t.Error("local action", r.Code, e)
			}
		}
		return "done", nil
	}}
	k, err := NewKernel(t.Context(), t.TempDir(), "service", "user", "node", gen, rt, func(m protocol.Message) error { frames <- m; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	p, err := openPrimary(k.root, bot, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	k.stores[bot] = p
	if _, err = p.commit(t.Context(), "init", []Change{{Body: "existing", Evidence: nonce()}}, nil); err != nil {
		t.Fatal(err)
	}
	run := func(model string, args map[string]string) string {
		t.Helper()
		m := protocol.Message{Type: protocol.TurnOffer, RequestID: nonce(), ConnectionID: gen, BotID: bot, HostEpoch: 1, SessionID: session, TurnID: nonce()}
		e := protocol.TurnEngine{MessageID: nonce(), Engine: "claude", Model: model}
		m.Payload = marshal(protocol.TurnOfferPayload{Mode: "direct", TurnEngine: e, Deadline: time.Now().Add(time.Second)})
		k.Handle(m)
		<-frames
		m.Type = protocol.TurnStart
		if args == nil {
			args = map[string]string{}
		}
		args["message"] = "周五想看中文总结"
		m.Payload = marshal(protocol.TurnStartPayload{TurnEngine: e, Origin: "owner_workbench", AllowedTools: []string{"read_memory_index", "remember_fact", "forget_fact"}, MemoryMode: "read_write", Input: marshal(args), ExpiresAt: time.Now().Add(time.Minute)})
		k.Handle(m)
		if f := <-frames; f.Type != protocol.TurnFinish {
			t.Fatal("local tool escaped", f.Type)
		}
		m.Type = protocol.TurnCommitted
		m.Payload = marshal(protocol.TurnCommittedPayload{Status: "succeeded", MessageID: e.MessageID, MemoryWrite: true})
		k.Handle(m)
		if args["op"] != "" {
			select {
			case f := <-frames:
				want := protocol.MemoryChangedPayload{Added: 1}
				if args["replacement"] != "" {
					want = protocol.MemoryChangedPayload{Edited: 1}
				} else if args["entry_id"] != "" {
					want = protocol.MemoryChangedPayload{Removed: 1}
				}
				if f.Type != protocol.MemoryChanged || f.TurnID != m.TurnID || f.SessionID != session || f.RequestID != e.MessageID || string(f.Payload) != string(marshal(want)) {
					t.Fatal("unsafe or incorrect memory delta")
				}
			case <-time.After(time.Second):
				t.Fatal("missing memory change")
			}
		}
		return <-pages
	}
	first := run("one", nil)
	if !strings.Contains(first, "existing") || run("one", nil) != first {
		t.Fatal("stateless second turn lost the committed hot page")
	}
	if run("one", map[string]string{"op": "remember_fact", "fact": "每周中文周报"}) != first {
		t.Fatal("uncommitted changes visible")
	}
	rows, e := parseFacts(run("one", nil))
	if e != nil || len(rows) != 2 {
		t.Fatal("missing unchanged facts")
	}
	var id string
	for _, f := range rows {
		if f.body == "每周中文周报" {
			id = f.id
		}
	}
	if id == "" {
		t.Fatal("new fact missing")
	}
	run("one", map[string]string{"op": "forget_fact", "entry_id": id, "replacement": "双周中文周报"})
	if d := run("one", nil); !strings.Contains(d, "双周") || !strings.Contains(d, "existing") || strings.Contains(d, "每周中文周报") {
		t.Fatal("update delta")
	}
	if d := run("two", nil); !strings.Contains(d, "双周") || !strings.Contains(d, "existing") {
		t.Fatal("model switch")
	}
	old := session
	session = nonce()
	if d := run("two", map[string]string{"op": "forget_fact", "entry_id": id}); !strings.Contains(d, "双周") {
		t.Fatal("new session")
	}
	session = old
	if d := run("two", nil); d != first || run("two", nil) != first {
		t.Fatal("old session not invalidated")
	}
}
