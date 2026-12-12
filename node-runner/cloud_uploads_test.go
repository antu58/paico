package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antu58/skiff/packages/protocol"
)

func TestCloudUploadIsolationAndWarmWorkspace(t *testing.T) {
	var measured atomic.Int64
	var fail atomic.Bool
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/cloud-node/storage/report" || r.Header.Get("Authorization") != "Bearer scoped" {
			t.Errorf("unexpected report")
		}
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		var data struct {
			Bytes int64 `json:"file_bytes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
		}
		measured.Store(data.Bytes)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	user, session := strings.Repeat("a", 32), strings.Repeat("b", 32)
	box := &userContainer{user: user, id: "warm", dir: t.TempDir()}
	s := &sharedTenant{box: box, root: t.TempDir()}
	cfg := config{UserID: user, Server: core.URL, shared: s}
	h := &cloudUploads{secret: strings.Repeat("z", 32)}
	h.tenants.Store(user, uploadTenant{cfg, "scoped"})
	post := func(owner, chat, name, secret string, size int64, want int) protocol.CloudUpload {
		t.Helper()
		q := url.Values{"user_id": {owner}, "session_id": {chat}, "filename": {name}}
		r := httptest.NewRequest("POST", "/internal/cloud-uploads?"+q.Encode(), strings.NewReader("data"))
		r.ContentLength = size
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: want %d got %d", name, want, w.Code)
		}
		var out protocol.CloudUpload
		if want == 201 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	post(user, session, "a.txt", "", 4, 401)
	post("../a", session, "a.txt", h.secret, 4, 400)
	post(session, session, "a.txt", h.secret, 4, 503)
	post(user, "../b", "a.txt", h.secret, 4, 400)
	for _, bad := range []string{".", "..", "../a", `a\b`, "a\na", "a\x00"} {
		post(user, session, bad, h.secret, 4, 400)
	}
	post(user, session, "file", h.secret, protocol.MaxCloudUploadBytes+1, 413)
	post(user, session, "file", h.secret, 5, 400)
	box.mu.Lock()
	post(user, session, "busy", h.secret, 4, 429)
	box.mu.Unlock()
	for i, name := range []string{"a.txt", "a (1).txt"} {
		result := post(user, session, "a.txt", h.secret, 4, 201)
		if result.Filename != name || result.VirtualPath != "/uploads/"+session+"/"+name || result.SizeBytes != 4 || measured.Load() != int64(4*(i+1)) {
			t.Fatalf("bad receipt: %+v, bytes %d", result, measured.Load())
		}
	}
	for _, root := range []string{s.root, box.dir} {
		dir := filepath.Join(root, "workspace", "uploads", session)
		if data, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(data) != "data" {
			t.Fatal("missing upload", err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
			t.Fatal("unexpected upload entries", entries, err)
		}
	}
	if image := os.Getenv("SKIFF_TEST_UPLOAD_IMAGE"); image != "" {
		mount := "type=bind,src=" + filepath.Join(box.dir, "workspace") + ",dst=" + containerWork + ",readonly"
		out, err := exec.CommandContext(t.Context(), "docker", "run", "--rm", "--pull=never", "--network=none", "--read-only", "--mount", mount, image, "cat", containerWork+"/uploads/"+session+"/a (1).txt").CombinedOutput()
		if err != nil || string(out) != "data" {
			t.Fatalf("sandbox read: %s %v", out, err)
		}
	}
	fail.Store(true)
	post(user, session, "rollback", h.secret, 4, 503)
	fail.Store(false)
	for _, root := range []string{s.root, box.dir} {
		if _, err := os.Stat(filepath.Join(root, "workspace", "uploads", session, "rollback")); !os.IsNotExist(err) {
			t.Fatal("report failure retained bytes")
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(s.root, "workspace", "uploads", user)); err != nil {
		t.Fatal(err)
	}
	post(user, user, "escape", h.secret, 4, 503)
	if entries, err := os.ReadDir(outside); err != nil || len(entries) > 0 {
		t.Fatal("symlink escape")
	}
	if err := os.Remove(filepath.Join(s.root, "workspace", "uploads", user)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(box.dir, "workspace", "uploads", session, "a.txt"), []byte("uncommitted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := box.clear(false); err != nil {
		t.Fatal(err)
	}
	work, err := prepareSharedWorkspace(t.Context(), cfg, session)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(work.work, "uploads", session, "a.txt")); err != nil || string(data) != "data" {
		t.Fatal("next turn lost admitted bytes", err)
	}
}
