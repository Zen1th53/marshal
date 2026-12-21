//go:build darwin

package processgroup

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// processTable lists the live processes in one kernel snapshot.
func processTable() ([]processEntry, error) {
	infos, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	table := make([]processEntry, 0, len(infos))
	for i := range infos {
		if entry, ok := kinfoEntry(&infos[i]); ok {
			table = append(table, entry)
		}
	}
	return table, nil
}

func kinfoEntry(info *unix.KinfoProc) (processEntry, bool) {
	if info.Proc.P_stat == processZombie || info.Proc.P_pid <= 0 || info.Proc.P_starttime.Sec == 0 {
		return processEntry{}, false
	}
	return processEntry{
		ref:    Reference{int(info.Proc.P_pid), kernelStart(info)},
		parent: int(info.Eproc.Ppid),
		group:  int(info.Eproc.Pgid),
	}, true
}

// signalReference signals exactly the pinned process; one that has exited, or
// whose PID now belongs to another process, is left alone without an error.
// macOS has no process handle to signal through, so the identity is read
// immediately before the signal.
func signalReference(ref Reference, sig syscall.Signal) error {
	current, alive, err := ReferenceOf(ref.PID)
	if err != nil {
		return err
	}
	if !alive || current != ref {
		return nil
	}
	if err := syscall.Kill(ref.PID, sig); err != nil && err != syscall.ESRCH {
		return err
	}
	return nil
}

// superviseOwned gives the worker its own process group and ends that group
// with the worker, the owner or a termination signal. macOS has no subreaper,
// so a tool that leaves the group has to be found by identity (Descendants).
func superviseOwned(argv []string, lost <-chan struct{}) int {
	attr := &syscall.SysProcAttr{Setpgid: true}
	// On a terminal the worker's group must be the foreground one, or its
	// first read from the terminal would suspend it.
	if foreground, err := unix.IoctlGetInt(int(os.Stdin.Fd()), unix.TIOCGPGRP); err == nil && foreground == syscall.Getpgrp() {
		attr.Foreground = true
		attr.Ctty = int(os.Stdin.Fd())
	}
	return superviseGroup(argv, attr, lost)
}
