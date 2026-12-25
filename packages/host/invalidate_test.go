package host

import (
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestHostInvalidate(t *testing.T) {
	var hits int
	k, err := NewKernel(t.Context(), t.TempDir(), "service", "user", "device", "generation", Runtime{Invalidate: func(bot, session string) {
		if bot == "" && session == "" { // Kernel.Close drains every scope.
			return
		}
		if bot != "pai" || session != "topic" {
			t.Error("wrong scope")
		}
		hits++
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	m := protocol.Message{Type: protocol.HostInvalidate, RequestID: nonce(), ConnectionID: "stale", BotID: "pai", SessionID: "topic"}
	k.Handle(m)
	m.ConnectionID = "generation"
	k.Handle(m)
	if hits != 1 {
		t.Fatal(hits)
	}
}
