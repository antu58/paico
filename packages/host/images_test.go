package host

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestTurnImages(t *testing.T) {
	root, session, id := t.TempDir(), nonce(), nonce()
	s := SessionStore{State: root, User: nonce(), Node: "desk"}
	bot, cache := nonce(), nonce()
	dir := filepath.Join(hostRoot(root, s.Service, s.User, s.Node), bot, "sessions", session, cache, id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("\x89PNG\r\n\x1a\nfixture")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	check := func(path, mime, sum string, want int) {
		t.Helper()
		r := marshal(map[string]string{"id": id, "filename": "file", "path": path, "mime_type": mime, "sha256": sum})
		images, err := s.TurnImages(protocol.TurnStartPayload{BotID: bot, SessionID: session, CacheID: cache, Resources: []json.RawMessage{r}})
		if want < 0 {
			if err == nil || len(images) != 0 {
				t.Fatal("unsafe image")
			}
			return
		}
		if err != nil || len(images) != want || want > 0 && (images[0].MimeType != mime || string(images[0].Data) != string(data)) {
			t.Fatal("unexpected images", err)
		}
	}
	check(file, "image/png", digest, 1)
	check(file, "text/plain", digest, 0)
	check(file, "image/jpeg", digest, -1)
	check(file, "image/png", "wrong", -1)
	check(dir+"/../"+id+"/file", "image/png", digest, -1)
	check(filepath.Join(root, "file"), "image/png", digest, -1)
	outside := filepath.Join(t.TempDir(), "file")
	if err := os.Rename(file, outside); err != nil {
		t.Fatal(err)
	}
	check(file, "image/png", digest, -1)
	if err := os.Symlink(outside, file); err != nil {
		t.Fatal(err)
	}
	check(file, "image/png", digest, -1)
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), dir); err != nil {
		t.Fatal(err)
	}
	check(file, "image/png", digest, -1)
}

func TestReadManagedImageChunk(t *testing.T) {
	s := SessionStore{State: t.TempDir(), User: strings.Repeat("1", 32), Node: "desk"}
	b := bytes.Repeat([]byte{9}, protocol.ResourceChunk+17)
	tr := protocol.Transfer{ChatBotID: strings.Repeat("a", 32), ChatSessionID: strings.Repeat("b", 32), ChatCacheID: strings.Repeat("c", 32), ID: strings.Repeat("d", 32), FileName: "ok.png", FileSize: int64(len(b)), SHA256: fmt.Sprintf("%x", sha256.Sum256(b)), TargetNodeID: "desk"}
	dir, err := s.Directory(tr.ChatBotID, tr.ChatSessionID, tr.ChatCacheID, true, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	file := filepath.Join(dir.Name(), tr.FileName)
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	m := protocol.Message{UserID: s.User, NodeID: s.Node, SessionID: tr.ChatSessionID, Transfer: &tr, Resource: &protocol.ResourceRPC{Op: "read_upload"}}
	for offset := 0; offset < len(b); offset += protocol.ResourceChunk {
		m.Resource.Offset = int64(offset)
		data, err := s.ReadUploadChunk(m)
		if err != nil || !bytes.Equal(data, b[offset:min(offset+protocol.ResourceChunk, len(b))]) {
			t.Fatal("bad chunk", err)
		}
	}
	for _, patch := range []func(*protocol.Message){
		func(m *protocol.Message) { m.UserID = "other" },
		func(m *protocol.Message) { m.SessionID = "other" },
		func(m *protocol.Message) { m.NodeID = "other" },
		func(m *protocol.Message) { m.Transfer.ChatCacheID = strings.Repeat("e", 32) },
		func(m *protocol.Message) { m.Transfer.FileName = "../ok.png" },
		func(m *protocol.Message) { m.Transfer.SavedPath = file },
		func(m *protocol.Message) { m.Resource.Path = file },
		func(m *protocol.Message) { m.Resource.Offset = -1 },
		func(m *protocol.Message) { m.Resource.Offset = int64(len(b)) },
	} {
		forged, copyOfTr, q := m, tr, *m.Resource
		forged.Transfer, forged.Resource = &copyOfTr, &q
		patch(&forged)
		if _, err := s.ReadUploadChunk(forged); err == nil {
			t.Fatal("wrong tenant, scope, path or offset accepted")
		}
	}
	if err := os.Rename(file, file+".target"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".target", file); err != nil {
		t.Skip("symlink unavailable")
	}
	if _, err := s.ReadUploadChunk(m); err == nil {
		t.Fatal("symlink followed")
	}
}
