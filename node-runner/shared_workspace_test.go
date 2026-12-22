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

func TestSharedSuspensionPreservesPrivateWork(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	c := config{UserID: "user", StateDir: t.TempDir(), shared: &sharedTenant{root: t.TempDir()}}
	w, err := prepareSharedWorkspace(t.Context(), c, "job")
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(w.work, "output"), "pending")
	if err = w.suspend(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	w.close()
	if entries, e := os.ReadDir(w.saved); e != nil || len(entries) != 0 {
		t.Fatal("premature cloud publish")
	}
	w, err = prepareSharedWorkspace(t.Context(), c, "job")
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	checkFixture(t, filepath.Join(w.work, "output"), "pending")
	writeFixture(t, filepath.Join(w.saved, "output"), "concurrent")
	if err = w.publish(t.Context(), c, ""); !errors.Is(err, errCloudBusy) {
		t.Fatal(err)
	}
	checkFixture(t, filepath.Join(w.saved, "output"), "concurrent")
}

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
	w.close()
	w, err = prepareSharedWorkspace(ctx, c, "job")
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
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
