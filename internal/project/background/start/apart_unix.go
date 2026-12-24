//go:build unix

package start

import (
	"os/exec"
	"syscall"
)

// apart gives the program a session of its own, which no terminal ends.
func apart(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return nil
}
