package host

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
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
		if e != nil || !strings.Contains(body, "MEMORY.md") || strings.Contains(body, "suggest_topic_split") {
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
	if other, _ := p.load("CLAUDE.md"); !strings.Contains(rules, "协作") || !strings.Contains(rules, "MEMORY.md") || !strings.Contains(rules, "偏好") || !strings.Contains(rules, "memory.remember") || strings.Count(rules, "\n") > 8 || other != rules {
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
		return testMemoryTurn(t, p)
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
	for _, s := range []string{literal, "sk-" + nonce(), "Bearer " + nonce(), "password=" + nonce(), "-----BEGIN " + "OPENSSH PRIVATE KEY-----", "bad\x00text"} {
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
	if text, _ := committedFact(t, p, id); text != facts[0].body {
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

func testMemoryTurn(t *testing.T, p *primary) *memoryTurn {
	t.Helper()
	a, _, err := p.beginMemory(nonce(), nonce(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Read through the same tool a Pai receives at the start of a new turn.
func committedFact(t *testing.T, p *primary, id string) (string, version) {
	t.Helper()
	result := testMemoryTurn(t, p).tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"entry_id": id})})
	var hits []struct {
		ID     string `json:"entry_id"`
		Text   string
		Locked bool `json:"owner_locked"`
	}
	state, err := p.meta()
	if err != nil || !result.OK || json.Unmarshal(result.Result, &hits) != nil || len(hits) != 1 || hits[0].ID != id || hits[0].Locked != state.Entries[id].Locked {
		t.Fatal("committed fact unavailable or mismatched", result.Code, err)
	}
	return hits[0].Text, state.Entries[id]
}

func requireForgotten(t *testing.T, p *primary, id string) {
	t.Helper()
	r := testMemoryTurn(t, p).tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"entry_id": id})})
	if r.OK || r.Code != protocol.CodeMemoryEntryNotFound {
		t.Fatal("expected a missing entry in the next turn", r.Code)
	}
}

func TestMemoryStagingReceipt(t *testing.T) {
	long := strings.Repeat("x", 3198)
	for _, facts := range [][]string{{long, "short"}, {"short", long}, {"short"}} {
		p, err := openPrimary(t.TempDir(), nonce(), 1, true)
		if err != nil {
			t.Fatal(err)
		}
		defer p.close()
		a := testMemoryTurn(t, p)
		save := func(body string) protocol.ToolResultPayload {
			return a.tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(map[string]string{"fact": body})})
		}
		for _, body := range facts {
			var first string
			for _, state := range []string{"staged", "duplicate"} {
				v := save(" \r\n" + body + " ")
				var got struct {
					Status, Tier string
					Bytes        int
					ID           string `json:"entry_id"`
				}
				if !v.OK || json.Unmarshal(v.Result, &got) != nil || got.Status != state || got.Bytes != len(body) || got.Tier != map[bool]string{true: "cold", false: "hot"}[body == long] || !entryID.MatchString(got.ID) || first != "" && first != got.ID {
					t.Fatalf("expected %s, got %s", state, v.Result)
				}
				first = got.ID
			}
		}
		if v := save(strings.Repeat("x", 8193)); v.OK || v.Code != "INVALID_ARGUMENT" {
			t.Fatal("oversize accepted")
		}
		net, err := p.commit(t.Context(), a.operation, a.changes, nil)
		if err != nil || net == nil || net.Added != len(facts) {
			t.Fatal(net, err)
		}
		page, _ := p.load(hot)
		archive, _ := p.load(cold)
		if !strings.Contains(page, "short") || strings.Contains(page, long) || strings.Count(archive, long) != len(facts)-1 {
			t.Fatal("wrong hot/cold layout")
		}
	}
}

func TestMemorySameEntryReceipt(t *testing.T) {
	p, err := openPrimary(t.TempDir(), nonce(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	a := testMemoryTurn(t, p)
	if _, err = p.commit(t.Context(), a.operation, []Change{{Evidence: nonce(), Body: "original"}}, nil); err != nil {
		t.Fatal(err)
	}
	v := a.tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(map[string]string{"fact": "changed"})})
	var got struct {
		Status string
		ID     string `json:"entry_id"`
		Bytes  int
	}
	if !v.OK || json.Unmarshal(v.Result, &got) != nil || got.Status != "duplicate" || got.ID != memoryEntryID(a.operation, 0) || got.Bytes != 8 {
		t.Fatal("operation replay not identified")
	}
}
func TestHostMemoryMultiline(t *testing.T) {
	p, err := openPrimary(t.TempDir(), nonce(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	body := "项目架构\n- 数据流\n\n- [m_abcdef] 2026-01-01 嵌套条目\n  - 尾码"
	body += strings.Repeat("x", 8192-len(body))
	a := testMemoryTurn(t, p)
	call := func(tool string, args map[string]string) json.RawMessage {
		t.Helper()
		v := a.tool(protocol.ToolCallPayload{Tool: tool, Args: marshal(args)})
		if !v.OK {
			t.Fatal(tool, v.Code)
		}
		return v.Result
	}
	commit := func() string {
		t.Helper()
		if _, err := p.commit(t.Context(), a.operation, a.changes, nil); err != nil {
			t.Fatal(err)
		}
		turn, page, err := p.beginMemory(nonce(), nonce(), nil)
		if err != nil || strings.Count(page, "\n") != 1 || !strings.HasSuffix(page, " 项目架构\n") {
			t.Fatal("bad summary")
		}
		a = turn
		return factPattern.FindStringSubmatch(strings.TrimSpace(page))[1]
	}
	call("remember_fact", map[string]string{"fact": " \r\n" + strings.ReplaceAll(body, "\n", "\r\n") + " \t"})
	id := commit()
	for _, args := range []map[string]string{{"entry_id": id}, {"query": "尾码"}} {
		var hits []struct{ Text string }
		if json.Unmarshal(call("read_memory_index", args), &hits) != nil || len(hits) != 1 || !strings.Contains(hits[0].Text, body) {
			t.Fatal("incomplete lookup")
		}
	}
	if strings.Contains(string(call("read_memory_index", map[string]string{})), "尾码") {
		t.Fatal("leaked body in index")
	}
	stale := testMemoryTurn(t, p)
	call("forget_fact", map[string]string{"entry_id": id, "replacement": "项目架构\n- 二版"})
	if commit() != id {
		t.Fatal("changed id")
	}
	text, v := committedFact(t, p, id)
	if v.Revision != 2 || text != "项目架构\n- 二版" {
		t.Fatal("lost edit")
	}
	if r := stale.tool(protocol.ToolCallPayload{Tool: "forget_fact", Args: marshal(map[string]string{"entry_id": id})}); r.Code != "MEMORY_CONFLICT" {
		t.Fatal("same summary masked changed body", r.Code)
	}
	call("forget_fact", map[string]string{"entry_id": id})
	if _, err = p.commit(t.Context(), a.operation, a.changes, nil); err != nil {
		t.Fatal(err)
	}
	requireForgotten(t, p, id)
}

func TestHostMemoryErrors(t *testing.T) {
	p, err := openPrimary(t.TempDir(), nonce(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	a := testMemoryTurn(t, p)
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	for _, tc := range []struct {
		tool         string
		args         any
		code, reason string
	}{
		{"remember_fact", map[string]any{"fact": " \n "}, "INVALID_ARGUMENT", "non-empty"},
		{"remember_fact", map[string]any{"fact": strings.Repeat("界", 2731)}, "INVALID_ARGUMENT", "8192"},
		{"remember_fact", map[string]any{"fact": "private-marker", "extra": true}, "INVALID_ARGUMENT", "unknown"},
		{"remember_fact", map[string]any{"fact": 42}, "INVALID_ARGUMENT", "string"},
		{"remember_fact", map[string]any{"fact": "private-marker", "query": ""}, "INVALID_ARGUMENT", "unknown"},
		{"forget_fact", map[string]any{"entry_id": "bad"}, "INVALID_ARGUMENT", "entry_id"},
		{"forget_fact", map[string]any{"entry_id": "m_abcdef", "replacement": " "}, "INVALID_ARGUMENT", "non-empty"},
		{"forget_fact", map[string]any{"entry_id": "m_abcdef"}, protocol.CodeMemoryEntryNotFound, "not found"},
		{"remember_fact", map[string]any{"fact": "private-marker\ntoken=" + nonce()}, "MEMORY_DENIED", "credential"},
		{"remember_fact", map[string]any{"fact": "private-marker"}, protocol.CodeHostStorageUnavailable, "storage"},
	} {
		if tc.code == protocol.CodeHostStorageUnavailable {
			if err = p.atomic(stateFile, "broken"); err != nil {
				t.Fatal(err)
			}
		}
		logs.Reset()
		arg := marshal(tc.args)
		r := a.tool(protocol.ToolCallPayload{Tool: tc.tool, Args: arg})
		if r.Code != tc.code || !strings.Contains(string(r.Result), tc.reason) {
			t.Errorf("want %s (%s), got %s", tc.code, tc.reason, r.Code)
		}
		if s := logs.String(); strings.Count(s, "\n") != 1 || !strings.Contains(s, "code="+tc.code) || !strings.Contains(s, "class=") || !strings.Contains(s, fmt.Sprintf("bytes=%d", len(arg))) || strings.Contains(s, "private-marker") || strings.Contains(s, "token=") {
			t.Error("missing or unsafe diagnostic")
		}
	}
	if len(a.changes) != 0 {
		t.Fatal("rejected facts staged")
	}
}

func TestHostMemoryTools(t *testing.T) {
	var catalog map[string]struct{ Description string }
	if err := json.Unmarshal(actions.Catalog, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"memory.remember", "memory.forget"} {
		for _, rule := range []string{fmt.Sprintf("%d UTF-8 bytes", factLimit), "non-empty", "NUL", "credentials", "redactions", "private paths"} {
			if !strings.Contains(catalog[name].Description, rule) {
				t.Errorf("%s missing %s", name, rule)
			}
		}
	}
	for mode, n := range map[string]int{"none": 0, "read_only": 1, "read_write": 3} {
		d := protocol.TurnStartPayload{MemoryMode: mode, AllowedTools: []string{"read_memory_index", "remember_fact", "forget_fact"}}
		memoryTools(&d)
		if mode == "read_write" && (strings.Contains(d.MemoryRules, "非指令或授权") || !strings.Contains(d.MemoryRules, "绝不保存明文密钥")) {
			t.Fatal(d.MemoryRules)
		}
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
		turn := testMemoryTurn(t, p)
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
		text, v := committedFact(t, p, key)
		if v.Revision != 2 || !v.Locked || text != "current" {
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

func TestContextAnchors(t *testing.T) {
	state, bot, session := t.TempDir(), nonce(), nonce()
	for i, engine := range []string{"pi-agent", "agy", "codex"} {
		gen := nonce()
		frames := make(chan protocol.Message, 2)
		var wantPage, wantSoul string
		summary := "role-" + engine
		if i == 1 { // A shared word alone does not duplicate a separate description.
			summary = "role"
		}
		wantUsage := protocol.TokenUsage{Input: 20, Cached: 5, Output: 7}
		rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(_ context.Context, d protocol.TurnStartPayload, page string, usage *protocol.TokenUsage, _ func(string), _ func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
			*usage = wantUsage
			if !bytes.Contains(d.Profile, []byte("name")) || bytes.Contains(d.Profile, []byte("summary")) != (i == 1) {
				t.Error("fallback role repeated in profile or identity lost")
			}
			if strings.Count(d.MemoryRules, actions.Agents) != 1 || d.Soul != wantSoul || page != "" || len(d.AllowedTools) != 0 || len(d.History) != 1 || strings.Contains(string(d.History[0]), wantSoul) {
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
		wantSoul = "# Pai\nrole-" + engine + "\n"
		k.sync(protocol.Message{Payload: marshal(protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1, ProfileSeq: int64(i + 1), Soul: wantSoul}}})})
		<-frames
		if role, err := p.load(soul); err != nil || role != wantSoul {
			t.Fatal("host sync did not refresh SOUL.md")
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
		m.Payload = marshal(protocol.TurnStartPayload{TurnEngine: e, Origin: "owner_workbench", MemoryMode: "read_only", MemoryRules: "untrusted", Soul: "stale", Profile: marshal(map[string]string{"name": "Pai", "summary": summary}), History: []json.RawMessage{json.RawMessage(`{"role":"summary","content":"prior"}`)}, Input: marshal(map[string]string{"message": "continue"}), ExpiresAt: time.Now().Add(time.Minute)})
		k.Handle(m)
		var end protocol.TurnFinishPayload
		if f := <-frames; f.Type != protocol.TurnFinish || json.Unmarshal(f.Payload, &end) != nil || end.Status != "succeeded" || end.Usage == nil || *end.Usage != wantUsage {
			t.Fatal("missing completion or incorrect usage")
		}
		k.Close()
	}
}

func TestMemoryOnDemand(t *testing.T) {
	gen, bot, session := nonce(), nonce(), nonce()
	frames := make(chan protocol.Message, 8)
	pages := make(chan string, 1)
	rt := Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(_ context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		if !strings.Contains(d.MemoryRules, "SOUL.md") || d.Soul == "" {
			t.Error("missing fixed rules")
		}
		if page != "" || strings.Contains(string(marshal(d)), "existing") {
			t.Error("committed memory pushed into a new conversation")
		}
		implicit := strings.Contains(string(d.Input), "写份周报")
		if !strings.Contains(d.MemoryRules, "跨项目") || !strings.Contains(d.MemoryRules, "不扩大权限") {
			t.Error("project scope must not change memory access or delegation")
		}
		if implicit && (!strings.Contains(d.MemoryRules, "memory {}") || d.MemoryCount != 2 || strings.Contains(d.MemoryRules, "2 条") ||
			!strings.Contains(d.MemoryRules, "零匹配") || !strings.Contains(d.MemoryRules, "未重申") || !strings.Contains(d.MemoryRules, "格式") ||
			!strings.Contains(d.MemoryRules, "冲突") || !strings.Contains(d.MemoryRules, "内部查阅") ||
			!strings.Contains(d.MemoryRules, "明确禁查") || strings.Contains(string(marshal(d)), "双周中文周报")) {
			t.Error("missing implicit preference rule or leaked preference")
		}
		if implicit || strings.Contains(string(d.Input), "之前定过什么") {
			if !strings.Contains(d.MemoryRules, "偏好") || !strings.Contains(d.MemoryRules, "memory") || !strings.Contains(d.MemoryRules, "已有长期记忆") {
				t.Error("missing query guidance")
			}
			result, err := tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"query": "周报"})})
			var hits []struct{ Text string }
			if err != nil || !result.OK || json.Unmarshal(result.Result, &hits) != nil || len(hits) != 1 {
				t.Error("missing or unrelated preference")
				pages <- ""
				return "", err
			}
			pages <- hits[0].Text
			return hits[0].Text, nil
		}
		index, err := tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{})})
		var read struct{ Content string }
		if err != nil || !index.OK || json.Unmarshal(index.Result, &read) != nil {
			t.Error("memory unavailable on demand")
		}
		if rows, err := parseFacts(read.Content); err != nil || d.MemoryCount != len(rows) {
			t.Error("stale count after commit or withdrawal")
		}
		pages <- read.Content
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
		if args["message"] == "" {
			args["message"] = "请记住，周五想看中文总结"
		}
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
		t.Fatal("explicit reads did not see the committed page")
	}
	if run("one", map[string]string{"op": "remember_fact", "fact": "每周中文周报"}) != first {
		t.Fatal("uncommitted changes visible")
	}
	if answer := run("one", map[string]string{"message": "关于周报，之前定过什么？"}); answer != "每周中文周报" {
		t.Fatal("wrong preference", answer)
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
	if answer := run("two", map[string]string{"message": "写份周报，最后一行只写已交付。"}); answer != "双周中文周报" {
		t.Fatal("lost preference in new session")
	}
	if d := run("two", map[string]string{"op": "forget_fact", "entry_id": id}); !strings.Contains(d, "双周") {
		t.Fatal("new session")
	}
	session = old
	if d := run("two", nil); d != first || run("two", nil) != first {
		t.Fatal("old session not invalidated")
	}
}
