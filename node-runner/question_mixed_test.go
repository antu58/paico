package main

import (
	"strings"
	"testing"
)

func TestCloudMixedQuestionAndUnknownPermission(t *testing.T) {
	b := newCloudPathBoundary(config{shared: &sharedTenant{root: "/data/worker-workspaces/account"}}, sharedWorkspace{work: "/tmp/skiff-worker-turns/a/job"})
	s := newWorkerSummary("claude", nil, "")
	s.paths = b
	const q = `{"type":"worker_question","kind":"permission","title":"请确认","summary":"权限不足","options":[{"id":"retry","label":"继续"}]}`
	for _, text := range []string{"已准备资料。" + q, "\x60\x60\x60json\n" + strings.ReplaceAll(q, ",", ",\n") + "\n\x60\x60\x60\n等待确认", q + " trailing"} {
		s.set(text)
		if s.question == nil || s.summary != "" || s.blockedReason != "" {
			t.Fatal(text)
		}
	}
	s.set("命令未执行，report.txt 未生成。")
	if s.summary != "" || s.blockedReason == "" {
		t.Fatal("incomplete work reported as successful")
	}
	for _, text := range []string{"worker_question 表示提问事件。", "本次无需执行脚本，已回读文件。", "示例：{\"type\":\"other\"}"} {
		s.set(text)
		if s.question != nil || s.summary != text {
			t.Fatal(text)
		}
	}
	for _, p := range []string{"", "/tmp/skiff-hidden/a", "/data/cloud-private/file", "/data/worker-workspaces/another/a", "/opt/skiff/a", "/not-a-workspace/a"} {
		a := b.permissionQuestion("permission denied: "+p, "/tmp/skiff-worker-turns/a/job")
		if a == nil || a.BlockedPath == "/" || strings.Contains(a.Summary, "/") {
			t.Fatal(a)
		}
	}
}
