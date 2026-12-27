//go:build !linux

package main

import "os"

func runServerSession(config, string, string, string) error { return os.ErrInvalid }
