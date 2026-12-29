package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkerRuntimeExit(t *testing.T) {
	for _, exit := range []int{-1, 0, 17} {
		raw, err := json.Marshal(ExecutionFailure("agent_exit_nonzero", exit, false))
		var f struct {
			Exit *int `json:"exit_code"`
		}
		if err != nil || json.Unmarshal(raw, &f) != nil || f.Exit == nil || *f.Exit != exit {
			t.Errorf("lost exit status %d", exit)
		}
	}
	for _, code := range []string{"queue_timeout", "queue_full", "stale_lock_conflict", "agent_signaled", "turn_failed", "parse_failed", "no_terminal_frame", "empty_result", "host_lost", "disconnect_expired", "report_failed", "delivery_failed"} {
		if f := ExecutionFailure(code, 0, false); f.Code != code || f.Reason == "" || f.SuggestedAction == "" {
			t.Errorf("missing diagnosis for %s", code)
		}
	}
	if f := ExecutionFailure("fixture-private", 0, false); f.Code != "execution_failed" || strings.Contains(f.Reason, "fixture-private") {
		t.Fatal("accepted untrusted code")
	}
}
