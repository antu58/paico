package main

import (
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Unlike the installer fence this one is reversible and generation scoped.
func (d *deviceOperations) seatFence(id string, active bool) bool {
	d.admission.Lock()
	defer d.admission.Unlock()
	if active {
		if d.seatReservation == id {
			return false
		}
		d.seatReservation = id
	} else {
		if id != d.seatReservation {
			return false
		}
		d.seatReservation = ""
	}
	d.draining = d.updateDrain || active
	d.conn.SetDraining(d.draining)
	if d.kernel != nil {
		d.kernel.SeatDrain(active)
	}
	return active
}
func (d *deviceOperations) reportSeat(id string) {
	for {
		d.admission.Lock()
		current := d.seatReservation == id
		d.admission.Unlock()
		if !current {
			return
		}
		status := "busy"
		if !d.health(false).Busy {
			status = "idle"
		}
		if d.conn.Send(protocol.Message{Type: "seat_health", RequestID: id, ConnectionID: d.conn.generation, Status: status}) != nil {
			return
		}
		select {
		case <-d.ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
