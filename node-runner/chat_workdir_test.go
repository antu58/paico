package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestShortChatRecovery(t *testing.T) {
	c := config{StateDir: t.TempDir(), UserID: strings.Repeat("a", 32), NodeID: "desk"}
	d := protocol.TurnStartPayload{BotID: strings.Repeat("b", 32), SessionID: strings.Repeat("c", 32), CacheID: strings.Repeat("d", 32)}
	tmp, err := c.sessionStore().Directory(d.BotID, d.SessionID, d.CacheID, true, "tmp")
	if err != nil {
		t.Fatal(err)
	}
	dest := tmp.Name()
	tmp.Close()
	write := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "profile"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"profile/auth.json", "work.html"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir, lock, err := c.shortChat(d)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	write(dir)
	other := filepath.Join(c.StateDir, ".pai-"+rand.Text())
	write(other)
	external := t.TempDir()
	write(external)
	if runtime.GOOS != "windows" {
		linked, guard, err := c.shortChat(d)
		if err != nil {
			t.Fatal(err)
		}
		guard.Close()
		if err := os.Rename(linked, linked+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, linked); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Remove(linked) })
	}
	if err := os.WriteFile(other+".lock", []byte(`["`+filepath.Base(other)+`"]`), 0600); err != nil {
		t.Fatal(err)
	}
	c.recoverShortChats()
	if err := os.Remove(other + ".lock"); err != nil {
		t.Fatal("foreign lock changed", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "profile/auth.json")); err != nil {
		t.Fatal("active profile lost", err)
	}
	lock.Close() // Crash: the OS releases the lock without running cleanup.
	c.recoverShortChats()
	saved := filepath.Join(dest, filepath.Base(dir))
	for _, path := range []string{dir, dir + ".lock", filepath.Join(saved, "profile")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("private or stale data survived", path, err)
		}
	}
	for _, path := range []string{filepath.Join(saved, "work.html"), filepath.Join(other, "profile/auth.json"), filepath.Join(external, "profile/auth.json")} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "synthetic" {
			t.Fatal("unrelated or generated file changed", path, err)
		}
	}
	dir, lock, err = c.shortChat(d)
	if err != nil {
		t.Fatal(err)
	}
	write(dir)
	lock.Close()
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	c.recoverShortChats()
	for _, path := range []string{dir, dir + ".lock", dest} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("cleared generation restored", path, err)
		}
	}
}

func TestShortChatOwner(t *testing.T) {
	for _, mismatch := range []string{"device", "record", "directory"} {
		t.Run(mismatch, func(t *testing.T) {
			c := config{StateDir: t.TempDir(), NodeID: "desk"}
			dir, lock, err := c.shortChat(protocol.TurnStartPayload{})
			if err != nil {
				t.Fatal(err)
			}
			lock.Close()
			switch mismatch {
			case "device":
				c.NodeID = "another"
			case "record":
				if err := os.WriteFile(dir+".lock", []byte(`[null,null,null]`), 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Rename(dir, dir+"-old"); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(dir, "profile"), 0700); err != nil {
				t.Fatal(err)
			}
			c.recoverShortChats()
			if _, err := os.Stat(filepath.Join(dir, "profile")); err != nil {
				t.Fatal("unverified directory cleaned", err)
			}
		})
	}
}

func TestShortChatNoCache(t *testing.T) {
	c := config{StateDir: t.TempDir()}
	dir, lock, err := c.shortChat(protocol.TurnStartPayload{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "profile"), 0700); err != nil {
		t.Fatal(err)
	}
	lock.Close()
	c.recoverShortChats()
	if entries, err := os.ReadDir(c.StateDir); err != nil || len(entries) != 0 {
		t.Fatal("unscoped files retained", entries, err)
	}
}

func TestShortChatRetry(t *testing.T) {
	attempts := 0
	if err := retryChatCleanup(func() error {
		attempts++
		if attempts < 3 {
			return os.ErrPermission
		}
		return nil
	}); err != nil || attempts != 3 {
		t.Fatal("transient file lock", attempts, err)
	}
	attempts = 0
	if err := retryChatCleanup(func() error { attempts++; return os.ErrPermission }); err != os.ErrPermission || attempts != 5 {
		t.Fatal("persistent file lock", attempts, err)
	}
}
