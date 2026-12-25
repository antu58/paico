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
