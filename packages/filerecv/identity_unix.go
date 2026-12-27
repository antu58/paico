//go:build !windows

package filerecv

import (
	"os"

	"golang.org/x/sys/unix"
)

func resourceIdentity(f *os.File) (uint64, uint64) {
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Nlink != 1 {
		return 0, 0
	}
	return uint64(st.Dev), uint64(st.Ino)
}
