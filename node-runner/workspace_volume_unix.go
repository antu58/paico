//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func directoryIdentity(info os.FileInfo) [2]uint64 {
	s := info.Sys().(*syscall.Stat_t)
	return [2]uint64{uint64(s.Dev), uint64(s.Ino)}
}

func differentVolume(src, dst os.FileInfo) bool {
	return src.Sys().(*syscall.Stat_t).Dev != dst.Sys().(*syscall.Stat_t).Dev
}
