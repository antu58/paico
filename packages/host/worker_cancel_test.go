package host

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerRuntimeCancelExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewTransport(nil, "owner", "desk")
		for i := range 2 * maxWorkerSlots {
			j := protocol.Job{ID: fmt.Sprint(i)}
			c.CancelWorker(j.ID)
			if c.ReserveWorker(j) {
				t.Fatal("late dispatch was accepted")
			}
		}
		next := NewTransport(nil, "owner", "desk")
		if err := next.BindWorkers(c); err != nil {
			t.Fatal(err)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if len(next.canceled) != 0 || !next.Idle(nil) {
			t.Fatal("completed cancels survived their replay window")
		}
	})
}
