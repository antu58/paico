//go:build !darwin && !linux

package main

import (
	"os"
	"path/filepath"
)

func directoryIdentity(os.FileInfo) [2]uint64 { return [2]uint64{} }

func differentVolume(src, dst os.FileInfo) bool { return false }

const nonBlock = 0
const cloneMode = "copy_fallback"

func cloneFile(*os.File, string) bool { return false }

func installFile(stage, parent *os.File, tmp, name string, replace bool) error {
	a, b := filepath.Join(stage.Name(), tmp), filepath.Join(parent.Name(), name)
	if replace {
		return exchangeWorkerDirs(a, b)
	}
	if _, err := os.Lstat(b); !os.IsNotExist(err) {
		return os.ErrExist
	}
	return os.Rename(a, b)
}
