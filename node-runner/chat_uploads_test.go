package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestChatUploadCleanup(t *testing.T) {
	user, session := strings.Repeat("a", 32), strings.Repeat("b", 32)
	body := []byte("original")
	c := config{UserID: user, NodeID: "desk", ReceivedDir: t.TempDir(), StateDir: t.TempDir()}
	d := newDeviceOperations(t.Context(), c, nil)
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
	path := receive("")
	if data, err := os.ReadFile(path); err != nil || string(data) != string(body) {
		t.Fatalf("missing copy %s: %v", path, err)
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
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("copy retained")
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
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
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, path); err != nil {
		t.Fatal(err)
	}
	if d.deleteUpload(m) == nil {
		t.Fatal("followed a link")
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != string(body) {
		t.Fatal("original modified")
	}
}
