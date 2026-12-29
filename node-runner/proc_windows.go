//go:build windows

package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"github.com/antu58/paico/packages/host"
	"golang.org/x/sys/windows"
)

// Assign the runner before it can spawn anything. The only job handle is
// non-inheritable and intentionally lives until process exit (even a crash).
func ownDesktopTree() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err == nil {
		err = windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	}
	if err != nil {
		windows.CloseHandle(job)
	}
	return err
}

func reapDesktopTree(int) error { return syscall.EINVAL } // Contained by the Job instead.

func configureProcess(cmd *exec.Cmd) {
	host.HideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Terminate the process tree, not just the CLI parent.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if dir, err := windows.GetSystemDirectory(); err == nil {
			if err := host.BackgroundCommand(ctx, filepath.Join(dir, "taskkill.exe"), "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run(); err == nil {
				return nil
			}
		}
		return cmd.Process.Kill()
	}
}
