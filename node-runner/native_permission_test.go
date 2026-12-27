package main

import (
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestNativePermissionArguments(t *testing.T) {
	for engineName, full := range map[string]string{"codex": "danger-full-access", "claude": "bypassPermissions"} {
		legacy := protocol.Job{Engine: engineName}
		explicit := legacy
		explicit.Permission = full
		if strings.Join(executionArguments(legacy, engine{}), " ") != strings.Join(executionArguments(explicit, engine{}), " ") {
			t.Fatal("legacy execution changed")
		}
	}
	for _, name := range []string{"agy", "pi-agent", "gemini", "custom"} {
		if len((engine{managed: name}).permissionModes(t.Context(), "9.0.0")) != 0 {
			t.Fatal("unimplemented adapter advertised")
		}
	}
	for _, tt := range []struct{ engine, mode, want string }{
		{"codex", "read-only", "app-server --listen stdio://"},
		{"codex", "workspace-write", "app-server --listen stdio://"},
		{"claude", "default", "--permission-mode default"},
		{"claude", "acceptEdits", "--permission-mode acceptEdits"},
	} {
		args := strings.Join(executionArguments(protocol.Job{Engine: tt.engine, Permission: tt.mode}, engine{}), " ")
		if !strings.Contains(args, tt.want) || strings.Contains(args, "danger") || strings.Contains(args, "never") {
			t.Fatal(args)
		}
	}
}
