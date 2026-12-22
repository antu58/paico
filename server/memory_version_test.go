package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryPreviewAndSensitiveWrites(t *testing.T) {
	for _, n := range []int{95, 96, 97} {
		v := strings.Repeat("👩🏽‍💻", n)
		want := v
		if n > 96 {
			want = strings.Repeat("👩🏽‍💻", 95) + "…"
		}
		if memoryPreview(v, 96) != want {
			t.Fatal("grapheme split", n)
		}
	}
	for _, tail := range []string{"（不能截断）", "(不能截断)", "`code span`", "https://example.test/long"} {
		s := strings.Repeat("例", 92)
		if memoryPreview(s+tail, 96) != s+"…" {
			t.Fatal("partial span", tail)
		}
	}
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	for _, text := range []string{"sk-" + strings.Repeat("x", 22), "-----BEGIN " + "RSA PRIVATE KEY-----", "~/.ssh/id_fixture", "/data/user-cli-homes/example", "token=" + strings.Repeat("a", 24)} {
		f.tool(f.sender, "save_memory", map[string]any{"note": text}, 403)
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
	f.tool(key, "save_memory", map[string]any{"note": "越权写入"}, 403)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", job.Session)
	f.tool(key, "read_memory_index", nil, 403)
}
