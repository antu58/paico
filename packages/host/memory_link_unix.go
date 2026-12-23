//go:build unix

package host

import (
	"os"
	"syscall"
)

func singleLink(_ *os.File, st os.FileInfo) bool { return st.Sys().(*syscall.Stat_t).Nlink == 1 }
