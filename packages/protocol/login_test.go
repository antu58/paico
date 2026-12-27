package protocol

import (
	"encoding/json"
	"testing"
)

func TestLoginFrame(t *testing.T) {
	for _, code := range []string{"", "login_failed", "login_forbidden"} {
		data, err := json.Marshal(Message{Type: "terminal_close", SessionID: "fixture", Error: code})
		var legacy struct{ Type, Error string }
		if err != nil || json.Unmarshal(data, &legacy) != nil || legacy.Type != "terminal_close" || legacy.Error != code {
			t.Error("legacy close frame")
		}
	}
}
