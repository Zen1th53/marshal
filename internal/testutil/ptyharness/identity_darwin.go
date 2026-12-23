//go:build darwin

package ptyharness

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB in <sys/proc.h>

// startOf is the kernel's start value of a running process, "" when the
// process is gone or only waits to be reaped.
func startOf(pid int) (string, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return "", nil
		}
		return "", err
	}
	if info.Proc.P_stat == zombie {
		return "", nil
	}
	if info.Proc.P_pid != int32(pid) || info.Proc.P_starttime.Sec == 0 {
		return "", fmt.Errorf("process %d has no readable start time", pid)
	}
	return fmt.Sprintf("%d:%d", info.Proc.P_starttime.Sec, info.Proc.P_starttime.Usec), nil
}
