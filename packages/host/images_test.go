package host

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
