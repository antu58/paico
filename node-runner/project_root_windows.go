package main

import (
	"os"
	"syscall"
)

func directoryIdentity(info os.FileInfo) [2]uint64 {
	created := info.Sys().(*syscall.Win32FileAttributeData).CreationTime
	return [2]uint64{uint64(created.HighDateTime), uint64(created.LowDateTime)}
}
