package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedWorkspaceAdmitsCompletedBytesBeforePublishing(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer scoped" {
			t.Error("missing scoped credential")
		}
		if r.URL.Path == "/internal/cloud-node/storage/check" {
			var check struct {
				IncomingBytes int64 `json:"incoming_bytes"`
			}
			if err := json.NewDecoder(r.Body).Decode(&check); err != nil {
				t.Error(err)
			}
			if check.IncomingBytes > 4 {
				w.WriteHeader(413)
				return
			}
		}
		w.Write([]byte(`{"lease":"fixture"}`))
	}))
	defer server.Close()
	ctx := context.Background()
	c := config{UserID: "user", Server: server.URL, shared: &sharedTenant{root: t.TempDir()}}
	w, err := prepareSharedWorkspace(ctx, c, "job")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.work, "out"), []byte("good"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = w.publish(ctx, c, "scoped"); err != nil {
		t.Fatal(err)
	}
	w, err = prepareSharedWorkspace(ctx, c, "job")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.work, "out"), []byte("exceeds budget"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = w.publish(ctx, c, "scoped"); !errors.Is(err, errStorageExceeded) {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(w.saved, "out"))
	if err != nil || string(got) != "good" {
		t.Fatalf("retained output %q: %v", got, err)
	}
}
