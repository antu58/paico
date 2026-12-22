package main

import (
	"context"
	"testing"
	"time"
)

func TestStorageLeaseIsolation(t *testing.T) {
	var locks storageLeases
	ctx := context.Background()
	lease, err := locks.acquire(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	locks.release("two", lease)
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := locks.acquire(wait, "one"); err != context.DeadlineExceeded {
		t.Fatal("wrong tenant released writer", err)
	}
	other, err := locks.acquire(ctx, "two")
	if err != nil {
		t.Fatal(err)
	}
	locks.release("one", lease)
	next, err := locks.acquire(ctx, "one")
	if err != nil || lease == next {
		t.Fatal("writer token reused", err)
	}
	locks.release("one", lease)
	locks.release("two", other)
	if len(locks.byToken) != 1 || locks.byUser["one"].token != next {
		t.Fatal("stale release lost active writer")
	}
	locks.release("one", next)
	if len(locks.byToken)+len(locks.byUser) != 0 {
		t.Fatal("writer not reclaimed")
	}
}
