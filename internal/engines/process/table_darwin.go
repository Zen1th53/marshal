package process

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB in <sys/proc.h>

// started renders the raw start value. It is not converted with the clock: that
// moves when the clock is set.
func started(info *unix.KinfoProc) string {
	return fmt.Sprintf("%d:%d", info.Proc.P_starttime.Sec, info.Proc.P_starttime.Usec)
}

// bootID is empty, because here the start of a process is a time of the calendar.
func bootID() string { return "" }

// identify pins a live process; alive is false when it is gone.
func identify(pid int) (id identity, alive bool, err error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		// The kernel can answer with nothing for a process that has ended.
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return identity{}, false, nil
		}
		return identity{}, false, err
	}
	if info.Proc.P_stat == zombie {
		return identity{}, false, nil
	}
	if info.Proc.P_pid != int32(pid) || info.Eproc.Ucred.Uid != uint32(os.Geteuid()) || info.Proc.P_starttime.Sec == 0 {
		return identity{}, false, errors.New("the process cannot be verified")
	}
	return identity{pid, started(info)}, true, nil
}

// processTable lists the live processes in one look at the kernel.
func processTable() ([]entry, error) {
	infos, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	table := make([]entry, 0, len(infos))
	for i := range infos {
		info := &infos[i]
		if info.Proc.P_stat == zombie || info.Proc.P_pid <= 0 || info.Proc.P_starttime.Sec == 0 {
			continue
		}
		table = append(table, entry{
			id:     identity{int(info.Proc.P_pid), started(info)},
			parent: int(info.Eproc.Ppid), group: int(info.Eproc.Pgid),
		})
	}
	return table, nil
}
