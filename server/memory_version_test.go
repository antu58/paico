package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRejectSensitiveMemoryWrites(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	for _, text := range []string{"sk-" + strings.Repeat("x", 22), "-----BEGIN " + "RSA PRIVATE KEY-----", "~/.ssh/id_fixture", "/data/user-cli-homes/example", "token=" + strings.Repeat("a", 24)} {
		f.tool(f.sender, "remember_fact", map[string]any{"fact": text}, 403)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("rejected input reached disk")
	}
}

func TestMemoryReadOnlyIngressBoundToActiveTurn(t *testing.T) {
	im := newIMFixture(t)
	f := collaborationFixture{t: t, ctx: im.ctx, a: im.a, p: im.p}
	event := im.external("feishu", "group")
	exec(f.ctx, f.a.db, "UPDATE connectors SET trust_mode='bot_judged' WHERE id=$1", event.ConnectorID)
	im.submit(event, "查阅")
	job, _ := f.claim()
	data, key, _ := f.a.startTestCard(t, job)
	if data.MemoryMode != "read_only" || len(data.History) > 0 || strings.Contains(string(data.Input), "project_notes") {
		t.Fatal("ingress exceeded grant")
	}
	f.tool(key, "read_memory_index", nil, 403)
	f.tool(key, "remember_fact", map[string]any{"fact": "越权写入"}, 403)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", job.Session)
	f.tool(key, "read_memory_index", nil, 403)
}
