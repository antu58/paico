//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Electron creates the private runner group with detached:true.
func ownDesktopTree() error { return nil }

func workerSignal(state *os.ProcessState) string {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return unix.SignalName(status.Signal())
	}
	return ""
}

func inheritWorkerLock(cmd *exec.Cmd, lock *os.File) error {
	cmd.ExtraFiles = append(cmd.ExtraFiles, lock)
	return nil
}

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return terminateProcessTree(cmd.Process, os.Getpid())
	}
}

type processInfo struct {
	parent, group int
	start         uint64
}

type processTree map[int]uint64

// Keep the original birth time even after a shell is adopted by init.
// Only a still-matching process can contribute more descendants.
func (tree processTree) expand(snapshot map[int]processInfo) []int {
	children := make(map[int][]int)
	var queue []int
	self := os.Getpid()
	for pid, info := range snapshot {
		if pid <= 1 || pid == self {
			continue
		}
		if start, seen := tree[pid]; seen {
			if start == info.start {
				queue = append(queue, pid)
			}
		} else {
			children[info.parent] = append(children[info.parent], pid)
		}
	}
	previous := len(queue)
	for i := 0; i < len(queue); i++ {
		for _, pid := range children[queue[i]] {
			tree[pid] = snapshot[pid].start
			queue = append(queue, pid)
		}
	}
	return queue[previous:]
}

// Never signal a detached process by stale PID alone. On Linux FindProcess
// also pins the target with a pidfd when supported.
func signalDescendant(pid int, start uint64, sig syscall.Signal) {
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	defer p.Release()
	if info, ok := lookupProcess(pid); ok && info.start == start {
		_ = p.Signal(sig)
	}
}

// The launcher still owns the stalled child. Reuse the same birth-checked
// tree walk from a sibling, since the runner itself cannot handle EOF.
func reapDesktopTree(pid int) error {
	root, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer root.Release()
	return terminateProcessTree(root, os.Getppid())
}

func terminateProcessTree(root *os.Process, parent int) error {
	pgid := root.Pid // Setpgid creates a private group with the child's PID.
	if pgid <= 1 || pgid == os.Getpid() || pgid == syscall.Getpgrp() {
		return os.ErrProcessDone
	}
	snapshot := processSnapshot()
	if err := root.Signal(syscall.Signal(0)); err != nil {
		return err
	}
	tree := processTree{}
	if leader, ok := snapshot[pgid]; ok {
		if parent <= 1 || leader.parent != parent || leader.group != pgid {
			return os.ErrProcessDone
		}
		tree[pgid] = leader.start
	} else if parent != os.Getpid() {
		return os.ErrProcessDone
	}

	// Snapshot first: TERM may immediately sever every parent link. Only
	// broadcast to our original group, never a descendant's new group.
	children := tree.expand(snapshot)
	err := syscall.Kill(-pgid, syscall.SIGTERM)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	for _, pid := range children {
		if snapshot[pid].group != pgid {
			signalDescendant(pid, tree[pid], syscall.SIGTERM)
		}
	}
	groupAlive := err == nil
	deadline := time.Now().Add(250 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		snapshot = processSnapshot()
		for _, pid := range tree.expand(snapshot) {
			signalDescendant(pid, tree[pid], syscall.SIGTERM)
		}
		// The group can outlive its leader (e.g. an exit trap forked a
		// sleeper). Never retarget a group that vanished or changed leader.
		if leader, ok := snapshot[pgid]; ok && len(tree) != 0 && leader.start != tree[pgid] {
			groupAlive = false
		}
		groupAlive = groupAlive && !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
		if !groupAlive && snapshot != nil && !tree.alive(snapshot) {
			return nil
		}
	}
	if groupAlive {
		err = syscall.Kill(-pgid, syscall.SIGKILL)
	}
	for pid, start := range tree {
		if pid != pgid {
			signalDescendant(pid, start, syscall.SIGKILL)
		}
	}
	// Keep the task reservation until every observed descendant has
	// exited. Never signal a recycled PID or another worker's group.
	for snapshot := processSnapshot(); tree.alive(snapshot); snapshot = processSnapshot() {
		for _, pid := range tree.expand(snapshot) {
			signalDescendant(pid, tree[pid], syscall.SIGKILL)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (tree processTree) alive(snapshot map[int]processInfo) bool {
	for pid, start := range tree {
		if info, ok := snapshot[pid]; ok && info.start == start {
			return true
		}
	}
	return false
}
