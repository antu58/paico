package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestSessionCacheDirectory(t *testing.T) {
	s := SessionStore{State: t.TempDir(), Service: "https://example.test", User: nonce(), Node: "desktop"}
	bot, session, cache := nonce(), nonce(), nonce()
	fd, err := s.Directory(bot, session, cache, true)
	if err != nil {
		t.Fatal(err)
	}
	base := fd.Name()
	fd.Close()
	home := filepath.Join(hostRoot(s.State, s.Service, s.User, s.Node), bot)
	if base != filepath.Join(home, "sessions", session, cache) {
		t.Fatal("unexpected scope")
	}
	write := func(name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"task.py", "build/index.html", "cache/图像.png"} {
		write(filepath.Join(base, name))
	}
	kept := []string{filepath.Join(home, "MEMORY.md"), filepath.Join(home, "skills", "how.md"), filepath.Join(home, "sessions", nonce(), cache, "other.png"), filepath.Join(t.TempDir(), "project", "source.go"), filepath.Join(t.TempDir(), "saved", "图像.png"), filepath.Join(t.TempDir(), "received", "task.py")}
	for _, name := range kept {
		write(name)
	}
	if err := os.Symlink(filepath.Dir(kept[3]), filepath.Join(base, "repo")); err != nil {
		t.Fatal(err)
	}
	m := protocol.Message{UserID: s.User, NodeID: s.Node, BotID: bot, SessionID: session, Resource: &protocol.ResourceRPC{Op: "session_cache_size", Identity: cache}}
	if size, err := s.Cache(m); size != 18 || err != nil {
		t.Fatal(size, err)
	}
	m.Resource.Op = "clear_session_cache"
	for _, field := range []*string{&m.UserID, &m.NodeID, &m.SessionID, &m.BotID, &m.Resource.Identity, &m.Resource.Path, &m.Resource.Root} {
		old := *field
		*field = "../memory"
		if _, err = s.Cache(m); err == nil {
			t.Fatal("unsafe cleanup scope")
		}
		*field = old
	}
	if err := os.Rename(base, base+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(kept[3]), base); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Cache(m); err == nil {
		t.Fatal("accepted linked generation")
	}
	if err := os.Remove(base); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(base+"-old", base); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Cache(m); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(base); !os.IsNotExist(err) {
		t.Fatal("cache survived")
	}
	fresh := filepath.Join(filepath.Dir(base), nonce(), "new.txt")
	write(fresh)
	if _, err = s.Cache(m); err != nil {
		t.Fatal("lost acknowledgement replay", err)
	}
	for _, name := range append(kept, fresh) {
		if data, err := os.ReadFile(name); err != nil || string(data) != "sample" {
			t.Fatal("unrelated file changed", name)
		}
	}
}
