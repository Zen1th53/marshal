//go:build unix

package check

import (
	"context"
	"os/exec"
	"syscall"
)

// line is a command line with a family of its own, so that a stop ends everything
// it has started.
func line(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd
}
