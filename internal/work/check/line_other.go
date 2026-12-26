//go:build !unix

package check

import (
	"context"
	"os/exec"
)

func line(ctx context.Context, command string) *exec.Cmd {
	return exec.CommandContext(ctx, "cmd", "/C", command)
}
