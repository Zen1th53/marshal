package check

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Run runs a command line in a folder and gives everything it prints to out, one
// piece at a time. The code is -1 when it was not started or was ended by ctx.
func Run(ctx context.Context, folder, command string, out io.Writer) (code int) {
	cmd := line(ctx, command)
	cmd.Dir = folder
	for _, entry := range os.Environ() {
		// Marshal's own place in a repository would mislead a git in the tests.
		if !strings.HasPrefix(entry, "GIT_") && !strings.HasPrefix(entry, "MARSHAL_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "CI=1", "NO_COLOR=1") // no program waits for a key then
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); cmd.ProcessState == nil || err != nil && ctx.Err() != nil {
		return -1
	}
	return cmd.ProcessState.ExitCode()
}

// parts are folders that a project needs for its tests but that are in no commit.
var parts = []string{"node_modules", ".venv", "venv", "vendor"}

// Borrow lets a fresh copy of the project use such folders of another copy, by a
// link, and names them. What the copy has itself stays.
func Borrow(folder string, from ...string) (borrowed []string) {
	for _, name := range parts {
		here := filepath.Join(folder, name)
		if _, err := os.Lstat(here); err == nil {
			continue
		}
		for _, other := range from {
			there := filepath.Join(other, name)
			if info, err := os.Stat(there); err == nil && info.IsDir() && os.Symlink(there, here) == nil {
				borrowed = append(borrowed, name)
				break
			}
		}
	}
	return borrowed
}
