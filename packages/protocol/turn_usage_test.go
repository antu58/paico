package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTurnFinishUsage(t *testing.T) {
	for _, signal := range []string{"SIGALRM", "SIGVTALRM", "SIGPROF", "SIGTERM", "SIGKILL", "SIGPIPE"} {
		f := TurnFinishPayload{Diagnostics: &CLIDiagnostics{Signal: signal, Reason: "invalid_frame"}}
		f.SanitizeFailure()
		if f.Diagnostics.Signal != signal || f.Diagnostics.Reason != "invalid_frame" {
			t.Errorf("lost signal %s or preceding failure", signal)
		}
	}
	for _, usage := range []string{"", `,"usage":{"input_tokens":8,"cached_input_tokens":3,"output_tokens":2}`} {
		var f TurnFinishPayload
		if err := json.Unmarshal([]byte(`{"seq":1,"status":"failed","code":"private","text":"private","diagnostics":{"reason":"private","terminal":"private","signal":"private"}`+usage+"}"), &f); err != nil {
			t.Fatal(err)
		}
		f.SanitizeFailure()
		b, _ := json.Marshal(f)
		if strings.Contains(string(b), "private") || strings.Contains(string(b), `"usage"`) != (usage != "") {
			t.Fatal(string(b))
		}
	}
}
