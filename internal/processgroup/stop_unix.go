//go:build unix

package processgroup

import (
	"errors"
	"syscall"
	"time"
)

// StopGroup stops the private group of an owned terminal pane. The caller
// must verify that leader still identifies its launch before calling.
func StopGroup(leader int, grace time.Duration) error {
	if leader <= 1 || leader == syscall.Getpgrp() {
		return nil
	}
	group, err := syscall.Getpgid(leader)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil || group != leader {
		return err
	}
	return StopOwnedGroup(group, grace)
}

// StopOwnedGroup stops a private group recorded at launch. The group can
// still have members after its leader has exited and been reaped.
func StopOwnedGroup(group int, grace time.Duration) error {
	if group <= 1 || group == syscall.Getpgrp() {
		return nil
	}
	if err := syscall.Kill(-group, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(-group, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
