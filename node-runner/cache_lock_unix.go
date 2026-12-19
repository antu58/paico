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

func resourceIdentity(f *os.File) (uint64, uint64) {
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Nlink != 1 {
		return 0, 0
	}
	return uint64(st.Dev), uint64(st.Ino)
}

func singleCacheLink(f *os.File) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && st.Nlink == 1
}

func tryCacheLock(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
