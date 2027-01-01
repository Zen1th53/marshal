//go:build !windows

package git

import (
	"context"
	"os/exec"
	"syscall"
)

func gitCommand(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	// A git that is asked to end removes its lock files. A killed one leaves them.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	return cmd
}
