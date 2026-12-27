package main

import (
	"os"
	"testing"

	"github.com/antu58/paico/server/eventbus"
)

func testLiveBus(t *testing.T, channel string) eventbus.Bus {
	t.Helper()
	addr := os.Getenv("SKIFF_TEST_REDIS_ADDR")
	if addr == "" {
		return &eventbus.Memory{}
	}
	bus := &eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: channel + id()}
	t.Cleanup(func() {
		if err := bus.Close(); err != nil {
			t.Error(err)
		}
	})
	return bus
}
