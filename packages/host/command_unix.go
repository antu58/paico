//go:build !windows

package host

import (
	"context"
	"os/exec"
)

func BackgroundCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}
