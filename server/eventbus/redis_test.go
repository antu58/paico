package eventbus

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Use the real wire format to count dials, force a lost ACK, or stop reading
// after a command. No command payload or authentication data is logged.
type publisherPeer struct {
	addr                         string
	connections, auth, publishes atomic.Int32
	entered                      chan struct{}
	release                      chan struct{}
}

func localPublisherPeer(t *testing.T) *publisherPeer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &publisherPeer{addr: l.Addr().String(), entered: make(chan struct{}, 16), release: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			p.connections.Add(1)
			wg.Go(func() {
				defer conn.Close()
				stop := context.AfterFunc(ctx, func() { conn.Close() })
				defer stop()
				reader := bufio.NewReader(conn)
				for {
					raw, err := readRESP(reader, 0)
					if err != nil {
						return
					}
					args := raw.([]any)
					reply := ":1\r\n"
					switch args[0] {
					case "AUTH":
						p.auth.Add(1)
						reply = "+OK\r\n"
					case "SUBSCRIBE":
						reply = "*3\r\n$9\r\nsubscribe\r\n$5\r\nevent\r\n:1\r\n"
					case "PUBLISH":
						p.publishes.Add(1)
						switch args[1] {
						case "lost":
							return
						case "malformed":
							reply = "+OK\r\n"
						case "stall":
							p.entered <- struct{}{}
							select {
							case <-ctx.Done():
								return
							case <-p.release:
							}
						}
					default:
						t.Errorf("unexpected Redis verb")
						return
					}
					if _, err := io.WriteString(conn, reply); err != nil {
						return
					}
				}
			})
		}
	})
	t.Cleanup(func() { cancel(); l.Close(); wg.Wait() })
	return p
}

func TestRedisPublisher(t *testing.T) {
	testEvent := Event{ID: "one", Type: "session.updated", UserID: "owner"}
	t.Run("reuse", func(t *testing.T) {
		p := localPublisherPeer(t)
		r := &Redis{Addr: p.addr, Password: "fixture", Channel: "event"}
		defer r.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		sub, err := r.Subscribe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for range 100 {
			if err := r.Publish(ctx, testEvent); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("100 messages, %d publisher connections, %d authentications including subscriber", p.connections.Load()-1, p.auth.Load())
		if p.connections.Load() != 2 || p.auth.Load() != 2 || p.publishes.Load() != 100 {
			t.Error("publisher or subscriber did not retain its own connection")
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if err := r.Publish(ctx, testEvent); !errors.Is(err, net.ErrClosed) {
			t.Fatal("publish after close")
		}
		cancel()
		select {
		case _, ok := <-sub:
			if ok {
				t.Error("subscription should be closed")
			}
		case <-time.After(time.Second):
			t.Fatal("subscriber stuck")
		}
	})
	t.Run("discard", func(t *testing.T) {
		p := localPublisherPeer(t)
		r := &Redis{Addr: p.addr}
		defer r.Close()
		for _, ch := range []string{"lost", "malformed"} {
			r.Channel = ch
			if r.Publish(t.Context(), testEvent) == nil {
				t.Errorf("accepted %s acknowledgement", ch)
			}
		}
		r.Channel = "event"
		if err := r.Publish(t.Context(), testEvent); err != nil {
			t.Fatal(err)
		}
		if p.connections.Load() != 3 || p.publishes.Load() != 3 {
			t.Error("retried an uncertain publish or reused a broken connection")
		}
	})
	t.Run("bound and cancel", func(t *testing.T) {
		p := localPublisherPeer(t)
		r := &Redis{Addr: p.addr, Channel: "stall"}
		defer r.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		results := make(chan error, 12)
		for range 12 {
			go func() { results <- r.Publish(ctx, testEvent) }()
		}
		for range 4 {
			select {
			case <-p.entered:
			case <-time.After(2 * time.Second):
				t.Fatal("publisher capacity missing")
			}
		}
		// The remaining calls must be waiting for a slot, not a Redis reply.
		select {
		case <-p.entered:
			t.Error("publisher exceeded connection limit")
		case <-time.After(50 * time.Millisecond):
		}
		cancel()
		deadline := time.After(time.Second)
		for range 12 {
			select {
			case err := <-results:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("wrong cancellation: %T", err)
				}
			case <-deadline:
				t.Fatal("cancellation did not release blocked publishers")
			}
		}
		if p.publishes.Load() != 4 || p.connections.Load() != 4 {
			t.Fatal("queued work sent after cancellation")
		}
		close(p.release)
		if err := r.Publish(t.Context(), testEvent); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRedisPublisherLive(t *testing.T) {
	addr := os.Getenv("SKIFF_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set SKIFF_TEST_REDIS_ADDR")
	}
	r := &Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: fmt.Sprintf("skiff:test:publisher:%d", time.Now().UnixNano())}
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	ch, err := r.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		id := fmt.Sprint(i)
		if err := r.Publish(ctx, Event{ID: id, Type: "session.updated", UserID: "owner"}); err != nil {
			t.Fatal(err)
		}
		select {
		case e, ok := <-ch:
			if !ok || e.ID != id {
				t.Fatalf("delivery %d missing or out of order", i)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
