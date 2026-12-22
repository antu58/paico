package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestQuotaBusyBackoffAndCancellation(t *testing.T) {
	a := app{}
	user := id()
	token := a.storageLease(context.Background(), user)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	if _, err := a.tryStorageLease(ctx, user); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	time.AfterFunc(80*time.Millisecond, func() { a.releaseWriter(token) })
	next := a.storageLease(context.Background(), user)
	defer a.releaseWriter(next)
	if next == token {
		t.Fatal("reused grant")
	}
}
