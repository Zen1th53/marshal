//go:build !linux

package processgroup

import (
	"os/exec"
	"syscall"
	"time"
)

// killGrace lets a supervisor that is already cleaning up finish. Only a hung
// one uses all of it.
const killGrace = time.Second

// Wrap adds nothing here: this supervisor needs Linux. WrapOwned supervises a
// worker on macOS too.
func Wrap(*exec.Cmd) error { return nil }

// Stop asks the supervisor to stop its worker. A plain kill would end only the
// supervisor and leave the worker running.
func Stop(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(syscall.SIGTERM)
}

// Kill force-terminates the supervisor together with the worker's processes.
// It is the last resort after Stop and a grace period.
func Kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	supervisor, err := Identify(cmd)
	// The command still accepts a signal after its identity was read, so the
	// PID was not free, and not reused, when it was read.
	if gone := cmd.Process.Signal(syscall.Signal(0)); gone != nil {
		return gone
	}
	if err != nil || supervisor == (Reference{}) {
		return cmd.Process.Kill()
	}
	_, err = StopOwned(supervisor, StopOptions{Grace: killGrace})
	return err
}
