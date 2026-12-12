//go:build !linux

package main

import "os"

// Shared-host deployment is Linux only. Keep local fixtures portable.
func exchangeWorkerDirs(a, b string) error {
	prev := a + ".previous"
	if err := os.Rename(b, prev); err != nil {
		return err
	}
	if err := os.Rename(a, b); err != nil {
		_ = os.Rename(prev, b)
		return err
	}
	if err := os.Rename(prev, a); err != nil {
		_ = os.Rename(b, a)
		_ = os.Rename(prev, b)
		return err
	}
	return nil
}
