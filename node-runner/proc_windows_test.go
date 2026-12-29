package main

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"testing"
)

func TestHiddenCommand(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "node.exe", "C:\\PaiCo resources\\host.mjs")
	configureProcess(cmd)
	a := cmd.SysProcAttr
	if !a.HideWindow || a.CreationFlags&windows.CREATE_NO_WINDOW == 0 || a.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Fatal("visible console or missing process group")
	}
}
