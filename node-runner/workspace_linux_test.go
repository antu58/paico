package main

import (
	"os"
	"path/filepath"
	"testing"
)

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
