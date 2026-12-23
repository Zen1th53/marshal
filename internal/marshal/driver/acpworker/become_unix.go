//go:build unix

package acpworker

import (
	"os/exec"
	"syscall"
)

// become replaces this process by the command, so that whoever watches or stops
// it has the same process as before. It returns only when that fails.
func become(command, env []string) error {
	path, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, command, env)
}
