package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinuxIsolationBackend(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "exit 0")
	writeFixture(t, filepath.Join(j.Path, "base"), "original")
	g := c.grant(j.Path)
	w, err := openTaskWorkspace(t.Context(), c, j.ID, j.Path, g, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("backend:", w.mode)
	switch w.mode {
	case "overlay", "fuse-overlayfs":
		if w.unmount == nil {
			t.Fatal("missing unmount")
		}
	case "reflink_cow", "copy_fallback":
		if w.unmount != nil {
			t.Fatal("spurious mount")
		}
	default:
		t.Fatal(w.mode)
	}
	writeFixture(t, filepath.Join(w.dir, "base"), "isolated")
	checkFixture(t, filepath.Join(j.Path, "base"), "original")
	if err = w.commit(t.Context(), c, j.ID, j.Path, j.Path, g, &workspaceReceipt{}); err != nil {
		t.Fatal(err)
	}
	if err = w.close(); err != nil {
		t.Fatal(err)
	}
	checkFixture(t, filepath.Join(j.Path, "base"), "isolated")
	if _, err = os.Stat(w.dir); !os.IsNotExist(err) {
		t.Fatal("leaked mount")
	}
	if err = unix.Mkfifo(filepath.Join(j.Path, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = scanWorkspace(t.Context(), j.Path, t.TempDir()); err == nil {
		t.Fatal("FIFO accepted")
	}
}

// Model a live lower layer in a mountless container. Only the copy-up and
// whiteout are worker edits; the other editor's change is visible in merged.
func TestLinuxOverlayDelta(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "exit 0")
	for _, name := range []string{"mine", "other", "removed"} {
		writeFixture(t, filepath.Join(j.Path, name), "base")
	}
	root := t.TempDir()
	merged := testDir(t, filepath.Join(root, "merged"))
	upper := testDir(t, filepath.Join(root, "upper"))
	base, _, err := scanWorkspace(t.Context(), j.Path, merged)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(j.Path)
	if err != nil {
		t.Fatal(err)
	}
	w := taskWorkspace{dir: merged, source: j.Path, base: base, original: original, unmount: func() error { return nil }}
	writeFixture(t, filepath.Join(upper, "mine"), "changed")
	writeFixture(t, filepath.Join(merged, "mine"), "changed")
	writeFixture(t, filepath.Join(upper, ".wh.removed"), "")
	if err = os.Remove(filepath.Join(merged, "removed")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(merged, "other"), "edited")
	writeFixture(t, filepath.Join(j.Path, "other"), "edited")
	if err = w.commit(t.Context(), c, j.ID, j.Path, j.Path, c.grant(j.Path), &workspaceReceipt{}); err != nil {
		t.Fatal(err)
	}
	checkFixture(t, filepath.Join(j.Path, "mine"), "changed")
	checkFixture(t, filepath.Join(j.Path, "other"), "edited")
	if _, e := os.Stat(filepath.Join(j.Path, "removed")); !os.IsNotExist(e) {
		t.Fatal("whiteout lost")
	}
}

func TestLinuxOverlayOptionsAndCopyFallback(t *testing.T) {
	src := filepath.Join(t.TempDir(), "repo,other")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if mode, unmount := mountWorkspace(t.Context(), src, dst); mode != "" || unmount != nil {
		t.Fatal("unescaped mount option")
	}
	f, err := os.CreateTemp(src, "data")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString("content"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dst, "data")
	cloned, err := copyRegular(t.Context(), f, target, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("FICLONE:", cloned)
	checkFixture(t, target, "content")
	writeFixture(t, target, "new")
	checkFixture(t, f.Name(), "content")
}
