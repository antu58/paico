//go:build !windows && !darwin && !linux

package main

// Without a reliable process birth identifier, limit signals to the private group.
func processSnapshot() map[int]processInfo  { return nil }
func lookupProcess(int) (processInfo, bool) { return processInfo{}, false }
