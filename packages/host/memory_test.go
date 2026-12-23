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
		if ok, e := p.commit(t.Context(), a.operation, a.changes, nil); !ok || e != nil {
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
		call(a, "save_memory", map[string]string{"body": s}, false)
	}
	for _, s := range []string{"记住：密钥放设备本地", "token 和 secret 只保存代号", "密码由本人保管"} {
		call(a, "save_memory", map[string]string{"body": s}, true)
	}
	call(a, "write", map[string]string{"path": "memory/背景.md", "body": "周报包含部署变更"}, true)
	call(a, "edit", map[string]string{"path": "memory/背景.md", "hash": checksum("周报包含部署变更"), "old": "周报", "new": "报告"}, true)
	if !strings.Contains(call(a, "read", map[string]string{"path": "memory/背景.md"}, true), "报告包含部署变更") {
		t.Fatal("staged edit not visible")
	}
	commit(a)
	if !strings.Contains(call(local(), "find", map[string]string{"query": "部署"}, true), "背景.md") {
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
		call(a, "save_memory", map[string]string{"op": "write", "path": name, "body": "overwritten", "hash": checksum("private")}, false)
	}
	if data, e := os.ReadFile(outside); e != nil || string(data) != "private" {
		t.Fatal("sandbox escape")
	}
	before, _ := p.load(hot)
	a = local()
	if _, e := a.apply(protocol.ToolCallPayload{Tool: "save_memory", Args: marshal(map[string]string{"op": "write", "path": hot, "hash": checksum(before), "body": ""})}); e != errGuard {
		t.Fatal("bulk erase", e)
	}
	facts, _ := parseFacts(before)
	id := facts[0].id
	update := map[string]string{"op": "update", "entry_id": id, "body": "密码存设备本地"}
	b := local()
	call(a, "save_memory", update, true)
	call(b, "save_memory", update, true)
	commit(a)
	if ok, e := p.commit(t.Context(), b.operation, b.changes, nil); ok || e != errConflict {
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
	after, _ := p.load(hot)
	a = local()
	call(a, "save_memory", map[string]string{"op": "write", "path": hot, "body": restored, "hash": checksum(after)}, true)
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
	call(a, "save_memory", map[string]string{"op": "forget", "entry_id": id}, true)
	commit(a)
	for _, name := range []string{hot, cold, tomb} {
		data, _ := p.load(name)
		if strings.Contains(data, facts[0].body) || strings.Contains(data, id) != (name == tomb) {
			t.Fatal("withdrawal", name)
		}
	}
	call(local(), "save_memory", map[string]string{"body": facts[0].body}, false)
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
		if _, e = p.commit(t.Context(), nonce(), []Change{{Body: "obsolete", Evidence: nonce()}}, nil); e != errForgotten {
			t.Fatal("lost withdrawal")
		}
		p.close()
	}
}

func TestHostMemorySessionDeltas(t *testing.T) {
	gen, bot, session := nonce(), nonce(), nonce()
	frames := make(chan protocol.Message, 8)
	pages := make(chan string, 1)
	rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(_ context.Context, d protocol.TurnStartPayload, page string, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, []Change, error) {
		pages <- page
		var input map[string]string
		json.Unmarshal(d.Input, &input)
		if input["op"] != "" {
			r, e := tool(protocol.ToolCallPayload{Tool: "save_memory", Args: d.Input})
			if e != nil || !r.OK {
				t.Error("local action", r.Code, e)
			}
		}
		return "done", nil, nil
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
		m.Payload = marshal(protocol.TurnStartPayload{TurnEngine: e, Origin: "owner_workbench", AllowedTools: []string{"read_memory_index", "save_memory"}, MemoryMode: "read_write", Input: marshal(args), ExpiresAt: time.Now().Add(time.Minute)})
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
				if f.Type != protocol.MemoryChanged {
					t.Fatal(f.Type)
				}
			case <-time.After(time.Second):
				t.Fatal("missing memory change")
			}
		}
		return <-pages
	}
	if first := run("one", nil); !strings.Contains(first, "existing") || run("one", nil) != "" {
		t.Fatal("full then zero")
	}
	if run("one", map[string]string{"op": "add", "body": "每周中文周报"}) != "" {
		t.Fatal("duplicate page")
	}
	diff := run("one", nil)
	rows, e := parseFacts(diff)
	if e != nil || len(rows) != 1 || rows[0].body != "每周中文周报" {
		t.Fatal("not incremental")
	}
	id := rows[0].id
	run("one", map[string]string{"op": "update", "entry_id": id, "body": "双周中文周报"})
	if d := run("one", nil); !strings.Contains(d, "双周") || strings.Contains(d, "existing") {
		t.Fatal("update delta")
	}
	if d := run("two", nil); !strings.Contains(d, "双周") || !strings.Contains(d, "existing") {
		t.Fatal("model switch")
	}
	old := session
	session = nonce()
	if d := run("two", map[string]string{"op": "forget", "entry_id": id}); !strings.Contains(d, "双周") {
		t.Fatal("new session")
	}
	session = old
	if d := run("two", nil); d != "removed ["+id+"]\n" || run("two", nil) != "" {
		t.Fatal("old session not invalidated")
	}
}
