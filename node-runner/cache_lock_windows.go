//go:build windows

package main

import (
	"golang.org/x/sys/windows"
	"io/fs"
	"os"
)

// File.Chmod is unsupported on Windows. Root.Chmod uses a handle-relative
// operation there and cannot escape the anchored version directory.
func chmodCacheFile(root *os.Root, name string, _ *os.File, mode fs.FileMode) error {
	return root.Chmod(name, mode)
}

func resourceIdentity(f *os.File) (uint64, uint64) {
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 {
		return 0, 0
	}
	return uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
}

func singleCacheLink(f *os.File) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}

func tryCacheLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
