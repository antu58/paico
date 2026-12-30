package host

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestSessionArtifact(t *testing.T) {
	s := SessionStore{State: t.TempDir(), Service: "https://example.test", User: nonce(), Node: "desktop"}
	name := "artifact-" + nonce() + ".html"
	q := &protocol.ResourceRPC{Op: "put_artifact", Identity: nonce(), Artifact: name}
	body := []byte(strings.Repeat("x", protocol.ResourceChunk))
	m := protocol.Message{UserID: s.User, NodeID: s.Node, BotID: nonce(), SessionID: nonce(), Resource: q, Data: body}
	reserve := int64(0)
	attempts := 0
	call := func(want string) protocol.Message {
		t.Helper()
		var out protocol.Message
		got := s.Artifact(m, &out, func(n int64) bool {
			if n > 0 {
				attempts++
			}
			reserve += n
			return true
		})
		if got != want || reserve != 0 || (got != "" && len(out.Data) != 0) {
			t.Fatalf("artifact %s %s %d", q.Op, got, reserve)
		}
		return out
	}
	file := filepath.Join(hostRoot(s.State, s.Service, s.User, s.Node), m.BotID, "sessions", m.SessionID, q.Identity, "tmp", name)
	m.Data = append(body, 'x')
	call("TOO_LARGE")
	m.Data = body
	ack := call("")
	if ack.Resource == nil || ack.Resource.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) || len(ack.Data) > 0 {
		t.Fatal("invalid receipt")
	}
	call("")
	if attempts != 1 {
		t.Fatal("replayed write reserved more bytes")
	}
	if st, err := os.Lstat(file); err != nil || st.Size() != int64(len(body)) || st.Mode().Perm() != 0600 {
		t.Fatal("wrong destination", err)
	}
	m.Data = []byte("different")
	call("FILE_CHANGED")
	m.Data = nil
	q.Op = "read_artifact"
	if string(call("").Data) != string(body) {
		t.Fatal("replay replaced body")
	}
	for field, foreign := range map[*string]string{&m.UserID: nonce(), &m.NodeID: "another", &q.Root: "/", &q.Path: file, &q.Artifact: "../" + name} {
		old := *field
		*field = foreign
		call("ACCESS_REVOKED")
		*field = old
	}
	for _, field := range []*string{&m.BotID, &m.SessionID, &q.Identity} {
		old := *field
		*field = nonce()
		call("NOT_FOUND")
		*field = old
	}
	q.Op = "session_cache_size"
	if size, err := s.Cache(m); err != nil || size != int64(len(body)) {
		t.Fatal("wrong usage", size, err)
	}
	q.Op = "read_artifact"
	if err := os.Rename(file, file+".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".tmp", file); err != nil {
		t.Fatal(err)
	}
	call("ACCESS_REVOKED")
	q.Op = "clear_session_cache"
	if _, err := s.Cache(m); err != nil {
		t.Fatal(err)
	}
	q.Op = "read_artifact"
	call("NOT_FOUND")
}
