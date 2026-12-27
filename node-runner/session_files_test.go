//go:build linux || darwin

package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestServerSessionFiles(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	c := config{StateDir: dir, Server: "https://example.invalid", UserID: "owner", NodeID: "node"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal("file operation failed")
		}
	}
	must(os.Chmod(dir, 0700))
	s, err := openSession(c)
	must(err)
	defer s.Close()
	if _, err = openSession(c); err == nil {
		t.Fatal("second writer")
	}
	key := rand.Text()
	must(s.save(key))
	check := func() {
		t.Helper()
		v, e := s.load()
		if e != nil || v != key {
			t.Fatal("lost original")
		}
	}
	check()
	path := filepath.Join(dir, ".session")
	tmp := path + ".new"
	must(os.Mkdir(tmp, 0700))
	if s.save(rand.Text()) == nil {
		t.Fatal("write should fail")
	}
	check()
	must(os.Remove(tmp))
	must(os.WriteFile(tmp, []byte("partial"), 0600))
	s.Close()
	s, err = openSession(c)
	must(err)
	defer s.Close()
	check()
	if _, err = os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("interrupted write")
	}
	reject := func() {
		t.Helper()
		if _, err := s.load(); err == nil {
			t.Fatal("unsafe session")
		}
	}
	must(os.Chmod(path, 0644))
	reject()
	must(os.Chmod(path, 0600))
	if os.Geteuid() == 0 {
		must(os.Chown(path, 1234, -1))
		reject()
		must(os.Chown(path, 0, -1))
	}
	must(os.Link(path, tmp))
	reject()
	must(os.Remove(tmp))
	must(os.Rename(path, tmp))
	must(os.Symlink(tmp, path))
	reject()
	must(os.Remove(path))
	must(os.Rename(tmp, path))
	must(os.WriteFile(path, []byte("{"), 0600))
	reject()
	must(s.clear())
	s.Close()
	must(os.Chmod(dir, 0755))
	if _, err = openSession(c); err == nil {
		t.Fatal("public state")
	}
	must(os.Chmod(dir, 0700))
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		must(os.Chown(dir, 1234, -1))
		if _, err = openSession(c); err == nil {
			t.Fatal("foreign state")
		}
		must(os.Chown(dir, 0, -1))
	}
	must(os.Symlink(dir, dir+"/link"))
	c.StateDir = dir + "/link/sub"
	if _, err = openSession(c); err == nil {
		t.Fatal("linked ancestor")
	}
}
