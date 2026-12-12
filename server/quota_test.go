package main

import (
	"context"
	"encoding/json"
	"github.com/antu58/skiff/resource/account"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultCloudQuota(t *testing.T) {
	t.Setenv("SKIFF_DEFAULT_CLOUD_QUOTA_BYTES", "")
	if got := account.DefaultPolicy().StorageQuotaBytes; got != 5368709120 {
		t.Fatalf("default quota = %d", got)
	}
	t.Setenv("SKIFF_DEFAULT_CLOUD_QUOTA_BYTES", "2048")
	if got := account.DefaultPolicy().StorageQuotaBytes; got != 2048 {
		t.Fatalf("configured quota = %d", got)
	}
}

func TestCombinedCloudStorage(t *testing.T) {
	root, transfers := t.TempDir(), t.TempDir()
	a := platformTestApp(t)
	a.root = root
	startTestResource(t, a)
	user, other := id(), id()
	exec(context.Background(), a.db, "INSERT INTO users(id,subject) VALUES($1,$1)", user)
	write := func(root, name string, size int) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(root, user+"/projects/project/file", 20)
	write(root, user+"/bots/bot/MEMORY.md", 30)
	write(root, user+"/bots/bot/rpc/session/sessions/history.jsonl", 40)
	write(t.TempDir(), user+"/workers/worker/result", 50)
	must(a.resource.call(context.Background(), "PUT", "/internal/storage/"+user+"/reports/worker", map[string]int64{"revision": 1, "file_bytes": 50}, &cloudStorage{}))
	write(transfers, user+"/staged", 60)
	write(root, other+"/secret", 999)
	write(transfers, other+"/staged", 999)
	if err := os.Symlink(filepath.Join(root, other), filepath.Join(root, user, "other")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, other, "secret"), filepath.Join(root, user, "external-file")); err != nil {
		t.Fatal(err)
	}
	check := func(want int64) {
		t.Helper()
		s := a.cloudStorage(context.Background(), a.db, user)
		if s.UsedBytes != want || s.WorkerUsedBytes != 50 || s.BotUsedBytes != want-50 || s.FreeBytes != s.QuotaBytes-want {
			t.Fatalf("usage = %+v; want %d", s, want)
		}
	}
	check(140)
	if err := os.RemoveAll(filepath.Join(root, user, "projects", "project")); err != nil {
		t.Fatal(err)
	}
	check(120)
	if err := os.RemoveAll(filepath.Join(root, user, "bots", "bot")); err != nil {
		t.Fatal(err)
	}
	check(50)
	if err := os.Remove(filepath.Join(transfers, user, "staged")); err != nil {
		t.Fatal(err)
	}
	check(50)
}

func TestQuotaHTTPError(t *testing.T) {
	s := cloudStorage{UsedBytes: 90, QuotaBytes: 100}
	h := func(incoming int64) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !account.Allows(s, incoming) {
				panic(quotaExceeded{s})
			}
			w.WriteHeader(204)
		})).ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
		return w
	}
	if w := h(10); w.Code != 204 {
		t.Fatalf("exact boundary rejected: %s", w.Body.String())
	}
	w := h(11)
	if w.Code != 413 {
		t.Fatalf("expected 413, got %d", w.Code)
	}
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
		cloudStorage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != quotaExceededCode || body.cloudStorage != s || body.Error == "" {
		t.Fatalf("invalid quota response %s (%v)", w.Body.String(), err)
	}
}

func TestQuotaWritersSerializePerUser(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	first, second := id(), id()
	exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,$1),($2,$2)", first, second)
	release := a.quotaWriteLock(ctx, first)
	unlocked := make(chan struct{})
	go func() {
		a.quotaWriteLock(ctx, first)()
		close(unlocked)
	}()
	// Different users never wait on this lease.
	a.quotaWriteLock(ctx, second)()
	select {
	case <-unlocked:
		t.Fatal("concurrent writer entered before lease release")
	case <-time.After(310 * time.Millisecond): // Cross the resource service's busy response.
	}
	release()
	select {
	case <-unlocked:
	case <-time.After(time.Second):
		t.Fatal("writer did not enter after lease release")
	}
}
