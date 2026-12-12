//go:build !windows

package main

import (
	"golang.org/x/sys/unix"
	"io/fs"
	"os"
)

func chmodCacheFile(_ *os.Root, _ string, f *os.File, mode fs.FileMode) error {
	return f.Chmod(mode)
}

func singleCacheLink(f *os.File) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && st.Nlink == 1
}

func tryCacheLock(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
