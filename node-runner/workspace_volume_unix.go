//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func differentVolume(src, dst os.FileInfo) bool {
	return src.Sys().(*syscall.Stat_t).Dev != dst.Sys().(*syscall.Stat_t).Dev
}
