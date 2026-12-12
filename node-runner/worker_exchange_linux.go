package main

import "golang.org/x/sys/unix"

// Cloud worker-workspaces is a single Linux volume. Exchange keeps the
// complete old or new directory visible even if the runner is killed.
func exchangeWorkerDirs(a, b string) error {
	return unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
}
