package centreproc

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Zen1th53/marshal/internal/processgroup"
	"golang.org/x/sys/unix"
)

func startTime(pid int) (string, error) {
	ref, alive, err := processgroup.ReferenceOf(pid)
	if err != nil || !alive {
		return "", err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(boot)) + ":" + ref.Start, nil
}

func workingDir(_ context.Context, pid int) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
}

func signalLaunch(ctx context.Context, receipt launch, ownsDir func(string) bool) error {
	fd, err := unix.PidfdOpen(receipt.PID, 0)
	if err != nil {
		return fmt.Errorf("stable process handle unavailable: %w", err)
	}
	defer unix.Close(fd)
	if err := verifyLaunch(ctx, receipt, ownsDir); err != nil {
		return err
	}
	return unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0)
}
