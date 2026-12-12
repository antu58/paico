package eventbus

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMemoryBroadcastAndCancel(t *testing.T) {
	bus := &Memory{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	event := Event{ID: "1", UserID: "a", Type: "node.registered"}
	if err = bus.Publish(ctx, event); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []<-chan Event{a, b} {
		select {
		case got := <-sub:
			if got.ID != event.ID || got.UserID != "a" {
				t.Fatal(got)
			}
		case <-time.After(time.Second):
			t.Fatal("delivery timed out")
		}
	}
	cancel()
	for _, sub := range []<-chan Event{a, b} {
		select {
		case _, open := <-sub:
			if open {
				t.Fatal("subscription must close")
			}
		case <-time.After(time.Second):
			t.Fatal("subscription leaked")
		}
	}
}

func TestRESPCommandUsesByteLengths(t *testing.T) {
	var buf strings.Builder
	if err := command(&buf, "PUBLISH", "events", "节点\r\n"); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "*3\r\n$7\r\nPUBLISH\r\n$6\r\nevents\r\n$8\r\n节点\r\n\r\n" {
		t.Fatal(buf.String())
	}
}
