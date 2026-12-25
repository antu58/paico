//go:build !darwin && !linux

package main

import (
	"os"
)

const nonBlock = 0
const cloneMode = "copy_fallback"

func cloneFile(*os.File, string) bool { return false }
