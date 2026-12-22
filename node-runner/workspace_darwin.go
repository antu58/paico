package main

import (
	"os"

	"golang.org/x/sys/unix"
)

const nonBlock = unix.O_NONBLOCK
const cloneMode = "apfs_cow"

func cloneFile(src *os.File, dst string) bool {
	return unix.Fclonefileat(int(src.Fd()), unix.AT_FDCWD, dst, 0) == nil
}

func installFile(stage, parent *os.File, tmp, name string, replace bool) error {
	flag := unix.RENAME_EXCL
	if replace {
		flag = unix.RENAME_SWAP
	}
	return unix.RenameatxNp(int(stage.Fd()), tmp, int(parent.Fd()), name, uint32(flag))
}
