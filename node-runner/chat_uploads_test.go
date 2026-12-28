package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestChatImage(t *testing.T) {
	c := config{ReceivedDir: t.TempDir(), StateDir: t.TempDir(), UserID: strings.Repeat("a", 32), NodeID: "desk"}
	data := []byte("\x89PNG\r\n\x1a\nfixture")
	tr := protocol.Transfer{ChatBotID: strings.Repeat("1", 32), ChatCacheID: strings.Repeat("2", 32), ID: strings.Repeat("b", 32), ChatSessionID: strings.Repeat("c", 32), TargetNodeID: c.NodeID, FileName: "screen shot.bin", FileSize: int64(len(data)), SHA256: hash(data)}
	r, err := c.receiveFile(tr)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = r.WriteChunk(data); err != nil {
		t.Fatal(err)
	}
	path, err := r.Publish(true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"id": tr.ID, "path": path, "filename": tr.FileName, "mime_type": "image/png", "sha256": tr.SHA256})
	dir := t.TempDir()
	turn := protocol.TurnStartPayload{BotID: tr.ChatBotID, CacheID: tr.ChatCacheID, SessionID: tr.ChatSessionID, Resources: []json.RawMessage{raw}}
	clean, err := c.stageImages(dir, turn)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "image-0.png")
	if got, err := os.ReadFile(file); err != nil || string(got) != string(data) {
		t.Fatal("missing snapshot", err)
	}
	clean()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("snapshot retained")
	}
	job := protocol.Job{BotID: tr.ChatBotID, ImageCacheID: tr.ChatCacheID, Task: "compare", UserID: c.UserID, ImageSession: turn.SessionID, Images: turn.Resources}
	job.Task, err = c.sessionStore().WorkerTask(job)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"", tr.ID} {
		args := codexArguments(protocol.Job{SessionRef: ref})
		if !slices.Contains(args, "danger-full-access") || slices.Contains(args, "view_image") || !strings.Contains(workerPrompt(job, nil), path) {
			t.Fatal("worker lost image access")
		}
	}
}

func TestChatUploadCleanup(t *testing.T) {
	user, session := strings.Repeat("a", 32), strings.Repeat("b", 32)
	body := []byte("original")
	c := config{UserID: user, NodeID: "desk", ReceivedDir: t.TempDir(), StateDir: t.TempDir()}
	d := newDeviceOperations(t.Context(), c, nil)
	tr := protocol.Transfer{ChatBotID: strings.Repeat("1", 32), ChatCacheID: strings.Repeat("2", 32), ID: strings.Repeat("c", 32), TargetNodeID: c.NodeID, ChatSessionID: session, FileName: "notes.txt", SHA256: hash(body), FileSize: int64(len(body))}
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
	if !inside(c.StateDir, path) || inside(c.ReceivedDir, path) {
		t.Fatal("chat copy still depends on the transfer directory")
	}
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
	for _, field := range []*string{&m.SessionID, &tr.ChatSessionID, &tr.ChatBotID, &tr.ChatCacheID, &tr.TargetNodeID, &tr.FileName, &tr.ID, &m.Resource.Path, &m.Resource.Root} {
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
	if err := os.Symlink(c.StateDir, alias); err != nil {
		t.Fatal(err)
	}
	d.config.StateDir = alias
	if d.deleteUpload(m) == nil {
		t.Fatal("accepted a linked state root")
	}
	d.config.StateDir = c.StateDir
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

func TestChatTextPage(t *testing.T) {
	c := config{UserID: strings.Repeat("a", 32), NodeID: "desk", ReceivedDir: t.TempDir(), StateDir: t.TempDir()}
	session := strings.Repeat("b", 32)
	data := []byte(strings.Repeat("😀", 4095) + "界" + "TAIL")
	tr := protocol.Transfer{ChatBotID: strings.Repeat("1", 32), ChatCacheID: strings.Repeat("2", 32), ID: strings.Repeat("c", 32), TargetNodeID: c.NodeID, ChatSessionID: session, FileName: "Paste-00000000-0000-4000-a000-000000000000.txt", FileSize: int64(len(data)), SHA256: hash(data)}
	receiver, err := c.receiveFile(tr)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	if err = receiver.WriteChunk(data); err != nil {
		t.Fatal(err)
	}
	path, err := receiver.Publish(true)
	if err != nil {
		t.Fatal(err)
	}
	read := func(scope string, offset int) protocol.ToolResultPayload {
		receipt, _ := json.Marshal(map[string]any{"text_upload": tr.ID, "filename": tr.FileName, "sha256": tr.SHA256, "offset": offset})
		return c.sessionStore().ChatTextPage(protocol.TurnStartPayload{BotID: tr.ChatBotID, SessionID: scope, CacheID: tr.ChatCacheID}, receipt)
	}
	var page struct {
		Content string
		Next    int `json:"next_offset"`
	}
	first := read(session, 0)
	if !first.OK || json.Unmarshal(first.Result, &page) != nil || page.Next != 4096 {
		t.Fatal("bad page")
	}
	last := read(session, page.Next)
	if !last.OK || json.Unmarshal(last.Result, &page) != nil || page.Content != "TAIL" {
		t.Fatal("tail lost")
	}
	if read(strings.Repeat("e", 32), 0).OK || read(session, 4101).OK {
		t.Fatal("invalid read")
	}
	if err = os.WriteFile(path, append(data[:len(data)-1], 'X'), 0600); err != nil {
		t.Fatal(err)
	}
	if read(session, 0).OK {
		t.Fatal("accepted changed file")
	}
}
