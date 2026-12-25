package main

import (
	"context"
	"github.com/antu58/paico/packages/protocol"
	"testing"
)

func TestHostUsage(t *testing.T) {
	f := newCollaborationFixture(t)
	got := make(chan deviceUsage, 4)
	f.a.deviceUsage = func(_ context.Context, u deviceUsage) { got <- u }
	m, next := f.startOwnerTurn("usage")
	send := func(id string) {
		frame := m.Message
		frame.ConnectionID = id
		must(m.send(hostEnvelope(protocol.TurnFinish, frame, map[string]any{"seq": 1, "text": "ok", "status": "succeeded", "usage": map[string]any{"input_tokens": 10, "cached_input_tokens": 3, "output_tokens": 4, "model": "spoof"}})))
	}
	send(id())
	send(m.ConnectionID)
	next(protocol.TurnCommitted)
	send(m.ConnectionID)
	select {
	case u := <-got:
		if u.Owner != f.p.UserID || u.Model == "spoof" || u.Kind != "chat" || u.Input != 10 || u.Output != 4 || u.Cached != 3 || u.Operation != "chat:"+m.TurnID || len(got) != 0 {
			t.Fatal(u)
		}
	default:
		t.Fatal("missing accepted usage")
	}
}
