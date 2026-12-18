package main

import (
	"strings"
	"testing"
)

func TestReplaceNodePreferenceUsesDeviceTermAndPreservesNotes(t *testing.T) {
	note := "我的历史笔记提到了工作节点。"
	old := note + "\n- 最近成功执行任务的工作节点：desktop-1；Agent：codex\n"
	got := replaceNodePreference(old, "desktop-2", "claude")
	if !strings.HasPrefix(got, old) ||
		!strings.Contains(got, nodePreferencePrefix+devicePreferencePrefix+"desktop-2；Agent：claude") {
		t.Fatalf("unexpected memory: %q", got)
	}
	again := replaceNodePreference(got, "desktop-2", "claude")
	if again != got {
		t.Fatalf("preference update not idempotent: %q", again)
	}
}
