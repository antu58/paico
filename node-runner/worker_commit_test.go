package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/storageusage"
)

func TestCloudWorkerShortCommitLeaseAndCombinedQuota(t *testing.T) {
	ctx := context.Background()
	t.Setenv("TMPDIR", t.TempDir())
	gate := make(chan struct{}, 1)
	var reported, limit atomic.Int64
	limit.Store(9)
	var reportsFail atomic.Bool
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "lease":
			gate <- struct{}{}
			_, _ = w.Write([]byte(`{"lease":"fixture"}`))
			return
		case "release":
			<-gate
		case "report", "check":
			var in map[string]int64
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if n, ok := in["file_bytes"]; ok {
				if reportsFail.Load() && n > reported.Load() {
					w.WriteHeader(503)
					return
				}
				reported.Store(n)
			} else if in["incoming_bytes"]+reported.Load() > limit.Load() {
				w.WriteHeader(413)
				return
			}
		default:
			t.Error("unexpected operation")
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer service.Close()
	base := config{Server: service.URL, UserID: "test", shared: &sharedTenant{root: t.TempDir()}}
	prepare := func(id string) (config, sharedWorkspace) {
		c := base
		if err := c.stageWorker(id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { removeTurn(c.turnDir) })
		w, err := prepareSharedWorkspace(ctx, c, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.close)
		if err = os.WriteFile(filepath.Join(w.work, "out"), []byte("12345"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(c.StateDir, "private"), []byte("large transient session"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = c.shared.check(ctx, c, "fixture", 5); err != nil {
			t.Fatal(err)
		}
		return c, w
	}
	c1, w1 := prepare("first")
	c2, w2 := prepare("second")
	if len(gate) != 0 || reported.Load() != 0 {
		t.Fatal("inference holds writer or exposes staging")
	}
	done := make(chan error, 2)
	go func() { done <- w1.publish(ctx, c1, "fixture") }()
	go func() { done <- w2.publish(ctx, c2, "fixture") }()
	var denied int
	for range 2 {
		if err := <-done; errors.Is(err, errStorageExceeded) {
			denied++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if denied != 1 || len(gate) != 0 || reported.Load() != 5 {
		t.Fatal("quota oversubscribed or lease not released")
	}
	limit.Store(20)
	c3, w3 := prepare("third")
	reportsFail.Store(true)
	if err := w3.publish(ctx, c3, "fixture"); err == nil {
		t.Fatal("publish with rejected report")
	}
	if n, err := storageusage.FileBytes(ctx, base.shared.root); err != nil || n != 5 || reported.Load() != n || len(gate) != 0 {
		t.Fatal(n, err)
	}
}
