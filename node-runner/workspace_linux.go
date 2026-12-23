package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const nonBlock = unix.O_NONBLOCK
const cloneMode = "reflink_cow"

func cloneFile(src *os.File, dst string) bool {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	err = unix.IoctlFileClone(int(out.Fd()), int(src.Fd()))
	if out.Close() != nil || err != nil {
		os.Remove(dst)
		return false
	}
	return true
}

func installFile(stage, parent *os.File, tmp, name string, replace bool) error {
	flag := unix.RENAME_NOREPLACE
	if replace {
		flag = unix.RENAME_EXCHANGE
	}
	return unix.Renameat2(int(stage.Fd()), tmp, int(parent.Fd()), name, uint(flag))
}

// Never pass option separators from a user path to either mount parser.
// A failed mount leaves the original empty mountpoint for the clone path.
func mountWorkspace(ctx context.Context, src, dst string) (string, func() error) {
	root := filepath.Dir(dst)
	if strings.ContainsAny(src+root, ",:\\") {
		return "", nil
	}
	upper, work := filepath.Join(root, "upper"), filepath.Join(root, "work")
	if os.Mkdir(upper, 0700) != nil || os.Mkdir(work, 0700) != nil {
		return "", nil
	}
	opts := "lowerdir=" + src + ",upperdir=" + upper + ",workdir=" + work
	if unix.Mount("overlay", dst, "overlay", unix.MS_NODEV|unix.MS_NOSUID, opts) == nil {
		return "overlay", func() error { return unix.Unmount(dst, unix.MNT_DETACH) }
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	before, err := os.Stat(dst)
	if err != nil {
		return "", nil
	}
	cmd := exec.CommandContext(ctx, "fuse-overlayfs", "-o", opts+",nodev,nosuid", dst)
	cmd.WaitDelay = time.Second
	_ = cmd.Run()
	after, err := os.Stat(dst)
	if err != nil || os.SameFile(before, after) {
		return "", nil
	}
	return "fuse-overlayfs", func() error {
		if err := unix.Unmount(dst, unix.MNT_DETACH); err == nil || errors.Is(err, unix.EINVAL) {
			return nil
		}
		return exec.Command("fusermount3", "-uz", dst).Run()
	}
}
