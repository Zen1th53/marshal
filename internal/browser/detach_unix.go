//go:build unix

package browser

import (
	"os/exec"
	"syscall"
)

func detach(process *exec.Cmd) {
	process.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
