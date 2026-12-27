package main

import (
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestLoginClose(t *testing.T) {
	for raw, want := range map[string]string{"": "", "login_forbidden": "login_forbidden", "legacy fixture": "login_failed", "login_timeout": "login_timeout", "login_cancelled": "login_cancelled", "login_start_failed": "login_start_failed"} {
		got := loginClose(protocol.Message{Type: "terminal_close", SessionID: "id", Error: raw, Data: []byte("fixture")})
		if got.Error != want || got.Data != nil || got.SessionID != "id" || got.Type != "terminal_close" {
			t.Error("unsafe login frame")
		}
	}
}
