package main

import (
	"github.com/gorilla/websocket"
	"testing"
)

func TestSeatDrain(t *testing.T) {
	d := &deviceOperations{}
	d.seatFence("first", true)
	d.seatFence("second", true)
	d.seatFence("first", false)
	if !d.draining {
		t.Fatal("stale resume")
	}
	d.seatFence("second", false)
	if d.draining {
		t.Fatal("not resumed")
	}
	for _, reason := range []string{"evicted_by_swap", "evicted_after_drain"} {
		if !deviceRevoked(&websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: reason}) {
			t.Fatal(reason)
		}
	}
}
