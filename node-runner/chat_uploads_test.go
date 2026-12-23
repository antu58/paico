package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestChatUploadCleanup(t *testing.T) {
	user, session := strings.Repeat("a", 32), strings.Repeat("b", 32)
	body := []byte("original")
	for _, cloud := range []bool{false, true} {
		c := config{UserID: user, NodeID: "desk", ReceivedDir: t.TempDir(), StateDir: t.TempDir()}
		var used atomic.Int64
		if cloud {
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch filepath.Base(r.URL.Path) {
				case "lease":
					_, _ = w.Write([]byte(`{"lease":"fixture"}`))
					return
				case "release":
				case "report", "check":
					var in map[string]int64
					if json.NewDecoder(r.Body).Decode(&in) != nil {
						t.Error("missing storage measurement")
					}
					if n, ok := in["file_bytes"]; ok {
						used.Store(n)
					} else if used.Load()+in["incoming_bytes"] > int64(len(body)) {
						w.WriteHeader(413)
						return
					}
				default:
					t.Error("unexpected storage call")
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			defer core.Close()
			c.Server, c.NodeID = core.URL, "pool-1"
			c.shared = &sharedTenant{root: t.TempDir(), box: &userContainer{user: user, id: "warm", dir: t.TempDir()}}
		}
		d := newDeviceOperations(t.Context(), c, "synthetic", nil)
		tr := protocol.Transfer{ID: strings.Repeat("c", 32), TargetNodeID: c.NodeID, ChatSessionID: session, FileName: "notes.txt", SHA256: hash(body), FileSize: int64(len(body))}
		m := protocol.Message{Transfer: &tr, UserID: user, SessionID: session, Resource: &protocol.ResourceRPC{}}
		receive := func(want string) string {
			t.Helper()
			var out protocol.Message
			for _, op := range []string{"begin", "write", "commit"} {
				m.Resource.Op = op
				m.Data = body
				if code := d.resourceTarget(m, &out); code != "" && op != "commit" || op == "commit" && code != want {
					t.Fatalf("%s: %q want %q", op, code, want)
				}
			}
			d.wg.Wait()
			return tr.SavedPath
		}
		paths := []string{receive("")}
		if cloud {
			if used.Load() != int64(len(body)) {
				t.Fatal("missing billable bytes")
			}
			paths = []string{filepath.Join(c.shared.root, "workspace", tr.SavedPath), filepath.Join(c.shared.box.dir, "workspace", tr.SavedPath)}
			receive("CLOUD_STORAGE_QUOTA_EXCEEDED")
		}
		for _, path := range paths {
			if data, err := os.ReadFile(path); err != nil || string(data) != string(body) {
				t.Fatalf("missing copy %s: %v", path, err)
			}
		}
		m.Resource.Op = "delete_upload"
		original := filepath.Join(c.ReceivedDir, tr.FileName)
		if err := os.WriteFile(original, body, 0600); err != nil {
			t.Fatal(err)
		}
		tr.SavedPath = original
		if d.deleteUpload(m) == nil {
			t.Fatal("trusted an arbitrary saved_path")
		}
		tr.SavedPath = ""
		m.UserID = strings.Repeat("d", 32)
		if d.deleteUpload(m) == nil {
			t.Fatal("accepted another account")
		}
		m.UserID = user
		tr.SHA256 = hash([]byte("tampered"))
		if d.deleteUpload(m) == nil {
			t.Fatal("deleted a different file")
		}
		tr.SHA256 = hash(body)
		for _, field := range []*string{&m.SessionID, &tr.ChatSessionID, &tr.TargetNodeID, &tr.FileName, &tr.ID, &m.Resource.Path, &m.Resource.Root} {
			old := *field
			*field = "../notes.txt"
			if d.deleteUpload(m) == nil {
				t.Fatal("accepted an unscoped deletion")
			}
			*field = old
		}
		if err := d.deleteUpload(m); err != nil {
			t.Fatal(err)
		}
		if err := d.deleteUpload(m); err != nil {
			t.Fatal("lost acknowledgement replay", err)
		}
		for _, path := range paths {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("copy retained")
			}
		}
		if used.Load() != 0 {
			t.Fatal("quota not released")
		}
		if !cloud {
			if err := os.WriteFile(paths[0], body, 0600); err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(t.TempDir(), "linked")
			if err := os.Symlink(c.ReceivedDir, alias); err != nil {
				t.Fatal(err)
			}
			d.config.ReceivedDir = alias
			if d.deleteUpload(m) == nil {
				t.Fatal("accepted a linked receive root")
			}
			d.config.ReceivedDir = c.ReceivedDir
			if err := os.Remove(paths[0]); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(original, paths[0]); err != nil {
				t.Fatal(err)
			}
			if d.deleteUpload(m) == nil {
				t.Fatal("followed a link")
			}
		}
		if data, err := os.ReadFile(original); err != nil || string(data) != string(body) {
			t.Fatal("original modified")
		}
	}
}
