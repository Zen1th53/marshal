//go:build darwin

package processgroup

import (
	"os"
	"syscall"
	"time"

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

// BootID names this start of the machine. A PID and a start value prove a
// process only within the same one.
func BootID() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }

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

// workerGrace is how long a worker started through WrapOwned may take to finish.
const workerGrace = parentChildGrace

// superviseOwned gives the worker its own process group and ends that group
// with the worker, the owner or a termination signal. macOS has no subreaper,
// so tools that leave the group are recorded by identity while the worker
// runs and stopped by it when the worker is interrupted. A tool that left the
// group and lost its parents between two looks is not found.
func superviseOwned(argv []string, lost <-chan struct{}, grace time.Duration) int {
	attr := &syscall.SysProcAttr{Setpgid: true}
	// On a terminal the worker's group must be the foreground one, or its
	// first read from the terminal would suspend it.
	if foreground, err := unix.IoctlGetInt(int(os.Stdin.Fd()), unix.TIOCGPGRP); err == nil && foreground == syscall.Getpgrp() {
		attr.Foreground = true
		attr.Ctty = int(os.Stdin.Fd())
	}
	return superviseGroup(argv, attr, lost, followTree, grace)
}

// sweepLimit bounds the sweep. With the group's own grace period it stays
// below the second after which callers kill a supervisor outright.
const sweepLimit = 500 * time.Millisecond

type workerTree struct{ set *ownedSet }

func followTree(worker int) treeFollower {
	ref, ok, err := ReferenceOf(worker)
	if err != nil || !ok {
		return workerTree{newOwnedSet()}
	}
	return workerTree{newOwnedSet(ref)}
}

func (t workerTree) record() { _ = t.set.refresh() }

func (t workerTree) sweep() {
	for deadline := time.Now().Add(sweepLimit); ; time.Sleep(stopPoll) {
		if err := t.set.refresh(); err == nil && len(t.set.live) == 0 || time.Now().After(deadline) {
			return
		}
		_ = t.set.force(Reference{})
	}
}
