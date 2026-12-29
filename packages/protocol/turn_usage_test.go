package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTurnFinishUsage(t *testing.T) {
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
