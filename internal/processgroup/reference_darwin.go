//go:build darwin

package processgroup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Reference binds a process PID to the start time the kernel recorded for it,
// to refuse PID reuse.
type Reference struct {
	PID   int    `json:"pid"`
	Start string `json:"start"`
}

const processZombie = 5 // SZOMB in <sys/proc.h>

var errSupervisionUnavailable = errors.New("recovered worker supervision unavailable")

// kernelStart renders the raw start value. It is deliberately not converted
// with the boot time or the wall clock: those move when the clock is set, and
// then two readers would disagree about the same process.
func kernelStart(info *unix.KinfoProc) string {
	return fmt.Sprintf("%d:%d", info.Proc.P_starttime.Sec, info.Proc.P_starttime.Usec)
}

// ReferenceOf pins a live process by PID; ok is false when it is gone. A
// process of another user is an error: it cannot be verified as ours.
func ReferenceOf(pid int) (Reference, bool, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		// kern.proc.pid can return an empty result for an exited process.
		// A signal-zero probe confirms absence without affecting a live PID.
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return Reference{}, false, nil
		}
		return Reference{}, false, err
	}
	if info.Proc.P_stat == processZombie {
		return Reference{}, false, nil
	}
	if info.Proc.P_pid != int32(pid) || info.Eproc.Ucred.Uid != uint32(os.Geteuid()) || info.Proc.P_starttime.Sec == 0 {
		return Reference{}, false, errors.New("unverified process identity")
	}
	return Reference{pid, kernelStart(info)}, true, nil
}

// Identify stays empty here: callers offer worker actions as soon as it
// returns an identity, and those actions are not connected on macOS yet.
// ReferenceOf reads the identity of a started command.
func Identify(cmd *exec.Cmd) (Reference, error) { return Reference{}, nil }

// RunningReference checks the pinned process without granting authority to an
// unrelated process that reused its PID.
func RunningReference(ref Reference) (bool, error) {
	if ref.PID <= 0 || ref.Start == "" {
		return false, errSupervisionUnavailable
	}
	current, alive, err := ReferenceOf(ref.PID)
	return alive && current == ref, err
}

// StopReference asks the pinned supervisor to stop its worker and waits for
// it to finish.
func StopReference(ref Reference) error {
	if ref.PID <= 0 || ref.Start == "" {
		return errSupervisionUnavailable
	}
	current, alive, err := ReferenceOf(ref.PID)
	if err != nil {
		return err
	}
	if !alive {
		return nil
	}
	if current != ref {
		return fmt.Errorf("worker supervisor PID reused: %d", ref.PID)
	}
	if err := signalReference(ref, syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		alive, err := RunningReference(ref)
		if err != nil {
			return err
		}
		if !alive {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("worker supervisor did not finish cleanup")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
