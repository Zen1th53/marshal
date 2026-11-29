//go:build !linux

package processcheck

import "syscall"

func descendantPIDs(pid int, _ string) []int {
	if pid > 0 && syscall.Kill(pid, 0) != syscall.ESRCH {
		return []int{pid}
	}
	return nil
}
