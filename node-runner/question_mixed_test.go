package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestCloudPiCommandDelivery(t *testing.T) {
	const files = "写入并回读文件，不要运行脚本、不要执行命令，回复中说明没有执行命令。"
	const run = "请运行 ./check.sh 生成 report.txt"
	const question = `{"type":"worker_question","kind":"permission","title":"请确认","summary":"权限不足","options":[{"id":"retry","label":"继续"}]}`
	const decision = `{"type":"worker_question","kind":"decision","title":"请确认","summary":"是否覆盖文件？","options":[{"id":"overwrite","label":"覆盖"}]}`
	const note = "本引擎不支持执行命令。"
	for _, tc := range []struct{ task, text, want string }{
		{files, "内容一致，核验完毕，没有执行命令。", "succeeded"},
		{files, "内容一致，核验完毕，未执行脚本。", "succeeded"},
		{files, "内容一致，核验完毕。" + note, "succeeded"},
		{files, "内容一致，核验完毕。云电脑内置引擎仅支持文件读写，无法执行命令或脚本。", "succeeded"},
		{files, "已核验文件，本次没有运行脚本，未调用 shell。", "succeeded"},
		{files, "未执行命令。脚本未执行。", "succeeded"},
		{"不能执行命令，只回读文件", "文件一致，没有执行命令。", "succeeded"},
		{"核对文件", "由于权限不足，未执行命令。", "capability_blocked"},
		{files, "因权限受限未能完成任务。", "execution_failed"},
		{files, "权限受限。" + note, "capability_blocked"},
		{files, "未能完成任务。" + note, "capability_blocked"},
		{files, note + decision, "capability_blocked"},
		{"执行脚本", "没有执行 shell 脚本的权限。", "capability_blocked"},
		{"请编写 check.sh，运行它并生成 report.txt。", "没有任何命令/脚本执行通道，report.txt 尚未生成", "capability_blocked"},
		{run, "没有任何脚本 / 命令执行环境。", "capability_blocked"},
		{run, "无法执行 shell 脚本", "capability_blocked"},
		{run, "由于没有命令执行权限，report.txt 尚未生成。", "capability_blocked"},
		{run, "无法执行 shell 脚本，report.txt 尚未生成。" + question, "capability_blocked"},
		{run, "没有可用的命令工具。" + question, "capability_blocked"},
		{run, "已写入脚本，没有执行命令。", "capability_blocked"},
		{"执行命令并核对结果", "未调用 shell。", "capability_blocked"},
		{"运行脚本并汇报", "未运行脚本。" + question, "capability_blocked"},
		{run, "脚本已保存，report.txt 未生成。", "capability_blocked"},
		{files, "report.txt 未生成。", "execution_failed"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			s := newWorkerSummary("pi", nil, "")
			s.paths, s.task = &cloudPathBoundary{}, tc.task
			s.event([]byte(fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":%q}]}}`, tc.text)))
			if s.question != nil || s.failed {
				t.Fatalf("unexpected suspension or agent error: %v", s.question)
			}
			if tc.want == "succeeded" {
				if s.blockedReason != "" || s.summary != tc.text {
					t.Fatalf("completed file delivery blocked: %s", s.blockedReason)
				}
			} else if s.summary != "" || s.blockedReason == "" || workerFailureClass(t.Context(), s.blockedReason) != tc.want || strings.Contains(s.blockedReason, "worker_question") {
				t.Fatalf("expected failure class %s, got summary=%q reason=%q", tc.want, s.summary, s.blockedReason)
			} else if tc.want == "capability_blocked" && s.blockedReason != commandCapabilityBlocked {
				t.Fatalf("expected command capability block, got %q", s.blockedReason)
			}
		})
	}
}

func TestCloudMixedQuestionAndUnknownPermission(t *testing.T) {
	b := newCloudPathBoundary(config{shared: &sharedTenant{root: "/data/worker-workspaces/account"}}, sharedWorkspace{work: "/tmp/skiff-worker-turns/a/job"})
	s := newWorkerSummary("pi", nil, "")
	s.paths = b
	const q = `{"type":"worker_question","kind":"permission","title":"请确认","summary":"权限不足","options":[{"id":"retry","label":"继续"}]}`
	for _, text := range []string{"已准备资料。" + q, "\x60\x60\x60json\n" + strings.ReplaceAll(q, ",", ",\n") + "\n\x60\x60\x60\n等待确认", q + " trailing"} {
		s.set(text)
		if s.question == nil || s.summary != "" || s.blockedReason != "" {
			t.Fatal(text)
		}
	}
	s.set("本会话没有命令执行能力。report.txt 尚未生成。" + q)
	if s.question != nil || s.summary != "" || !strings.Contains(s.blockedReason, "无法执行命令") {
		t.Fatal("unsupported command reported as success")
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
