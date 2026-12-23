package centreproc

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

func startTime(pid int) (string, error) {
	ref, alive, err := processgroup.ReferenceOf(pid)
	if err != nil || !alive {
		return "", err
	}
	return ref.Start, nil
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
