package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestInputLimitModelFailure(t *testing.T) {
	failure := runtimeFailure(422, []byte(`{"code":"cli_input_too_large"}`))
	if failure.cliCode() != "CLI_INPUT_TOO_LARGE" || failure.reason() != "单次输入过长，请分段发送" || failure.retryable() {
		t.Fatal(failure)
	}
}

func TestActionBridgeNativeFailureDoesNotReplay(t *testing.T) {
	for _, code := range []modelFailure{cliActionDenied, cliIncomplete} {
		failure := runtimeFailure(422, mustJSON(map[string]any{"code": code, "error": "private fixture"}))
		if failure != code || failure.retryable() || failure.cliCode() == "" || !strings.Contains(chatFailureReason(failure, ""), "已提交的任务") {
			t.Fatal("native failure lost or retryable", code)
		}
	}
}

func TestAgyAuthModelFailure(t *testing.T) {
	const payload = `{"code":"cli_auth_required","error":"https://example.invalid/private"}`
	for _, stream := range []bool{false, true} {
		status, body := 422, []byte(payload)
		if stream {
			var err error
			status, body, err = readRuntimeChatStream(strings.NewReader(`{"type":"error","status":422,"body":`+payload+`}`), nil)
			if err != nil {
				t.Fatal(err)
			}
		}
		failure := runtimeFailure(status, body)
		wrapped := fmt.Errorf("turn: %w", failure)
		if failure != cliAuthRequired || failureClass(wrapped).retryable() || chatFailureReason(wrapped, "") != "云端模型不可用，请选择其他模型或联系管理员" {
			t.Fatal("unexpected Agy failure classification")
		}
	}
	if runtimeFailure(422, []byte(`{"error":"cli_auth_required"}`)) != modelRejected || !runtimeFailure(503, nil).retryable() {
		t.Fatal("non-auth failures misclassified")
	}
}

// Mock the provider directory independently of runtime handoff assertions.
