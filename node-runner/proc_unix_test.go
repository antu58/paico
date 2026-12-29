//go:build darwin || linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWorkerProcessTreeCancellation(t *testing.T) {
	if dir := os.Getenv("PAICO_TEST_TREE_DIR"); dir != "" {
		// Model CLI -> detached shell -> sleep. The shell survives TERM and
		// forks a second sleeper in its handler, after the initial snapshot.
		child := exec.Command("/bin/sh", "-c", `
trap '' TERM
/bin/sleep 60 & first=$!
trap 'trap "" TERM; /bin/sleep 60 & echo $! > late; wait' TERM
echo "$$ $first" > ready
wait`)
		child.Dir = dir
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkerProcessTreeCancellation$")
	cmd.Env = append(os.Environ(), "PAICO_TEST_TREE_DIR="+dir)
	configureProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	var child, first, late int
	until := func(check func() bool, reason string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal(reason)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	until(func() bool {
		data, _ := os.ReadFile(filepath.Join(dir, "ready"))
		_, err := fmt.Sscan(string(data), &child, &first)
		return err == nil
	}, "detached shell did not start")
	root := cmd.Process.Pid
	for _, pid := range []int{child, first} {
		info, ok := lookupProcess(pid)
		if !ok || info.group != child || child == root || (pid == first && info.parent != child) || (pid == child && info.parent != root) {
			t.Fatalf("unexpected process tree: pid=%d info=%+v", pid, info)
		}
		defer signalDescendant(pid, info.start, syscall.SIGKILL)
	}
	other := exec.Command("/bin/sleep", "60")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
	}
	data, err := os.ReadFile(filepath.Join(dir, "late"))
	if _, parse := fmt.Sscan(string(data), &late); err != nil || parse != nil || late <= 1 {
		t.Fatal("detached process did not receive TERM before escalation")
	}
	if info, ok := lookupProcess(late); ok && info.group == child {
		defer signalDescendant(late, info.start, syscall.SIGKILL)
	}
	for _, pid := range []int{root, child, first, late} {
		until(func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH }, fmt.Sprintf("worker process %d survived", pid))
	}
	if err := other.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatal("unrelated sibling was stopped")
	}
}

func TestDesktopControlReaperRejectsAnotherLauncher(t *testing.T) {
	other := exec.Command("/bin/sleep", "30")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	// The reaper can only take a sibling, not even its own child.
	if reapDesktopTree(other.Process.Pid) != os.ErrProcessDone || other.Process.Signal(syscall.Signal(0)) != nil {
		t.Fatal("unrelated process group accepted")
	}
}

func TestProcessTreeDoesNotFollowReusedPID(t *testing.T) {
	tree := processTree{42: 100}
	tree.expand(map[int]processInfo{42: {start: 200}, 43: {parent: 42, start: 201}})
	if len(tree) != 1 || tree[42] != 100 {
		t.Fatal("recycled process became a worker ancestor")
	}
}
