package main

import (
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestSeatDrain(t *testing.T) {
	conn, _ := workerSocket(t)
	d := &deviceOperations{conn: conn}
	d.seatFence("first", true)
	d.seatFence("second", true)
	d.seatFence("first", false)
	if !d.draining || d.conn.ReserveWorker(protocol.Job{ID: "late"}) {
		t.Fatal("stale resume")
	}
	d.seatFence("second", false)
	if d.draining || !d.conn.ReserveWorker(protocol.Job{ID: "new"}) {
		t.Fatal("not resumed")
	}
	for _, reason := range []string{"evicted_by_swap", "evicted_after_drain", "cancelled"} {
		if !deviceRevoked(&websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: reason}) {
			t.Fatal(reason)
		}
	}
}
