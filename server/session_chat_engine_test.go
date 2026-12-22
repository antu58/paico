package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestHostFailureReasons(t *testing.T) {
	if cliInputTooLarge.cliCode() != "CLI_INPUT_TOO_LARGE" || cliInputTooLarge.reason() != "单次输入过长，请分段发送" {
		t.Fatal(cliInputTooLarge)
	}
	for _, code := range []modelFailure{cliActionDenied, cliIncomplete} {
		if !strings.Contains(chatFailureReason(code, ""), "已提交的任务") {
			t.Fatal("native failure lost", code)
		}
	}
	if chatFailureReason(fmt.Errorf("turn: %w", cliAuthRequired), "") != "云端模型不可用，请选择其他模型或联系管理员" {
		t.Fatal("unexpected auth failure classification")
	}
}
