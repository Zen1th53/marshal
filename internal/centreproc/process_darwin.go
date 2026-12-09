package centreproc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func startTime(pid int) (string, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		// kern.proc.pid can return an empty result for an exited process.
		// A signal-zero probe confirms absence without affecting a live PID.
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return "", nil
		}
		return "", err
	}
	if info.Proc.P_stat == 5 { // SZOMB
		return "", nil
	}
	if info.Proc.P_pid != int32(pid) || info.Eproc.Ucred.Uid != uint32(os.Geteuid()) || info.Proc.P_starttime.Sec == 0 {
		return "", errors.New("unverified process identity")
	}
	return fmt.Sprintf("%d:%d", info.Proc.P_starttime.Sec, info.Proc.P_starttime.Usec), nil
}

func workingDir(ctx context.Context, pid int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", fmt.Sprint(pid), "-d", "cwd", "-F0n").Output()
	if err != nil {
		return "", err
	}
	for field := range strings.SplitSeq(string(out), "\x00") {
		if path, ok := strings.CutPrefix(field, "n"); ok && filepath.IsAbs(path) {
			return filepath.EvalSymlinks(path)
		}
	}
	return "", errors.New("missing process working directory")
}

func signalLaunch(ctx context.Context, receipt launch, ownsDir func(string) bool) error {
	if err := verifyLaunch(ctx, receipt, ownsDir); err != nil {
		return err
	}
	// macOS has no process handle to signal through (Linux uses a pidfd), so
	// the start time is read again immediately before the signal: the window
	// in which the PID could be reused is the few instructions between this
	// check and kill(2), not the time verifyLaunch spent on lsof.
	if start, err := startTime(receipt.PID); err != nil || start != receipt.Start {
		return errors.New("process exited or its PID was reused")
	}
	return syscall.Kill(receipt.PID, syscall.SIGTERM)
}
