//go:build darwin || linux

package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"golang.org/x/sys/unix"
)

func workspaceAgent(t *testing.T, script string) (config, protocol.Job) {
	t.Helper()
	home := isolatedAgentHome(t)
	c, j, _ := localFixture(t, "codex", "exit 101")
	c.DeviceType = "desktop"
	c.toolbox = newToolbox(c.StateDir)
	private := testDir(t, filepath.Join(c.StateDir, "cli-home"))
	t.Setenv("PAICO_MANAGED_HOME", private)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	writeManagedFixture(t, c.toolbox, "codex", `#!/bin/sh
set -eu
test "$1 $2 $3" = "exec --sandbox workspace-write"
test "$HOME" = "`+private+`"
test "$CODEX_HOME" = "$HOME/.codex"
case "$*" in *'sandbox_workspace_write.writable_roots=[]'*'project_root_markers=[]'*) ;; *) exit 42;; esac
`+script+`
echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'
`)
	return c, j
}

func TestWorkspacePlan(t *testing.T) {
	for _, tc := range []struct{ name, code string }{
		{"project", ""}, {"subfolder", ""}, {"volume", "workspace_cross_volume"}, {"large", "workspace_limit"},
		{"fifo", "workspace_special_file"}, {"socket", "workspace_special_file"}, {"start", "agent_start_failed"}, {"permission", "workspace_permission_denied"}, {"missing", "invalid_directory"},
		{"escape", "workspace_unsafe"}, {"git-pointer", "workspace_unsafe"}, {"no-private-home", "workspace_special_file"}, {"exit", "agent_exit_nonzero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, j := workspaceAgent(t, `test "$(cat seed)" = input
pwd -P > output`)
			fifo := func() {
				if err := unix.Mkfifo(filepath.Join(j.Path, "socket-pipe"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.name {
			case "subfolder":
				fifo()
				testDir(t, filepath.Join(j.Path, ".git"))
				j.Path = testDir(t, filepath.Join(j.Path, "child"))
			case "volume", "missing":
				old := checkWorkspaceVolume
				t.Cleanup(func() { checkWorkspaceVolume = old })
				checkWorkspaceVolume = func(source, work string) error {
					if tc.name == "missing" {
						return os.ErrNotExist
					}
					return syscall.EXDEV
				}
			case "large":
				path := filepath.Join(j.Path, "sparse")
				writeFixture(t, path, "")
				if err := os.Truncate(path, 300<<30); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				fifo()
			case "socket":
				t.Chdir(j.Path) // Unix socket names have a short platform-dependent limit.
				socket, err := net.Listen("unix", "s")
				if err != nil {
					t.Fatal(err)
				}
				defer socket.Close()
			case "start":
				writeManagedFixture(t, c.toolbox, "codex", "#!/invalid-interpreter\n")
			case "permission":
				dir := testDir(t, filepath.Join(j.Path, "denied"))
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(dir, 0700) })
			case "git-pointer":
				writeFixture(t, filepath.Join(j.Path, ".git"), "gitdir: ../outside")
				fifo()
			case "escape":
				if err := os.Symlink("../outside", filepath.Join(j.Path, "link")); err != nil {
					t.Fatal(err)
				}
			case "no-private-home":
				fifo()
				t.Setenv("PAICO_MANAGED_HOME", "")
			case "exit":
				writeManagedFixture(t, c.toolbox, "codex", "#!/bin/sh\nexit 23\n")
			}
			writeFixture(t, filepath.Join(j.Path, "seed"), "input")
			conn, frames := workerSocket(t)
			if question := runJob(t.Context(), c, &cache{}, conn, j); question != nil {
				t.Fatal(question)
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			direct := tc.name == "volume" || tc.name == "large" || tc.name == "fifo" || tc.name == "socket"
			out := filepath.Join(j.Path, "output")
			if tc.code != "" {
				event := "worker_failure"
				if direct {
					event = "worker_direct"
				}
				log, err := os.ReadFile(filepath.Join(c.StateDir, event+".log"))
				if err != nil || !strings.Contains(string(log), tc.code) || !strings.Contains(string(log), "elapsed_ms=") || strings.Contains(string(log), j.Path) {
					t.Fatal("unsafe or missing diagnostic", err)
				}
			}
			if tc.code != "" && !direct {
				if result.Status != "failed" || result.Failure == nil || result.Failure.Code != tc.code || strings.Contains(result.Log, j.Path) || tc.name == "exit" && result.Failure.ExitCode != 23 {
					t.Fatal("missing safe failure", result.Failure)
				}
				if _, err := os.Stat(out); !os.IsNotExist(err) {
					t.Fatal("unexpected write")
				}
				return
			}
			var r workspaceReceipt
			if result.Status != "succeeded" || json.Unmarshal(result.Payload, &r) != nil {
				t.Fatal(result.Failure)
			}
			cwd := filepath.Join(workspaceRoot(c, j.ID), "merged")
			if direct {
				cwd = j.Path
			}
			if direct != (r.Mode == "direct_locked") || !direct && runtime.GOOS == "darwin" && r.Mode != "apfs_cow" {
				t.Fatal(r.Mode)
			}
			checkFixture(t, out, cwd+"\n")
			t.Log("managed Codex fixture read and wrote:", r.Mode)
		})
	}
}

func TestWorkspaceDirectCancelWait(t *testing.T) {
	c, j := workspaceAgent(t, "touch unexpected")
	lock := c.workspaceLock(c.grant(j.Path))
	lock <- struct{}{}
	defer func() { <-lock }()
	q, frames := testQueue(t, c)
	q.submitDispatch(j, "")
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	q.cancel(j.ID, nil)
	if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "canceled" {
		t.Fatal(m.Status)
	}
	q.wg.Wait()
	if _, err := os.Stat(filepath.Join(j.Path, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("canceled job launched")
	}
}

func TestWorkspaceDirectSerial(t *testing.T) {
	c, j := workspaceAgent(t, `mkdir exclusive || exit 12
sleep 0.15
rmdir exclusive
echo done >> writes`)
	if err := unix.Mkfifo(filepath.Join(j.Path, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	q, frames := testQueue(t, c)
	q.submitDispatch(j, "")
	j.ID = strings.Repeat("c", 32)
	q.submitDispatch(j, "")
	for range 2 {
		requireFrame(t, frames, protocol.WorkerRunning, "")
	}
	for range 2 {
		if m := requireFrame(t, frames, protocol.WorkerResult, ""); m.Status != "succeeded" {
			t.Fatal(m.Failure)
		}
	}
	checkFixture(t, filepath.Join(j.Path, "writes"), "done\ndone\n")
}
