package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/google/uuid"
)

const centreInstanceEnv = "MARSHAL_TUI_INSTANCE"

func newCentreInstance(root string) (string, error) {
	instance, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	id := instance.String()
	path := statepath.Path(root, "runtime", "control-centre-instance")
	temp, err := os.CreateTemp(filepath.Dir(path), ".control-centre-instance-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	_, err = fmt.Fprintln(temp, id)
	if err := errors.Join(err, temp.Close()); err != nil {
		return "", err
	}
	return id, os.Rename(temp.Name(), path)
}

func reapCentreInstance(ctx context.Context, root string) error {
	data, err := os.ReadFile(statepath.Path(root, "runtime", "control-centre-instance"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(data))
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("invalid earlier Marshal instance: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		pids, live, err := centreInstanceProcesses(ctx, id)
		if err != nil {
			return err
		}
		if !live {
			for _, pid := range pids {
				// Recheck just before signalling so a PID that was reused
				// during the process enumeration is outside this instance.
				if hasCentreInstance(pid, id) {
					if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
						return err
					}
				}
			}
			if len(pids) == 0 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			if live {
				return fmt.Errorf("earlier Marshal control centre is still running: %w", ctx.Err())
			}
			return fmt.Errorf("earlier Marshal processes have not exited: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func centreInstanceProcesses(ctx context.Context, id string) ([]int, bool, error) {
	out, err := exec.CommandContext(ctx, "/bin/ps", "-x", "-o", "uid=,pid=,stat=").Output()
	if err != nil {
		return nil, false, err
	}
	uid := strconv.Itoa(os.Geteuid())
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != uid || strings.HasPrefix(fields[2], "Z") {
			continue
		}
		pid, _ := strconv.Atoi(fields[1])
		if pid <= 1 {
			continue
		}
		member, board := centreInstanceMember(pid, id)
		if !member {
			continue
		}
		// If an earlier Board is alive on a different socket, leave
		// every member alone. Its owner must choose whether to replace it.
		if board {
			return nil, true, nil
		}
		pids = append(pids, pid)
	}
	return pids, false, nil
}

func hasCentreInstance(pid int, id string) bool {
	member, _ := centreInstanceMember(pid, id)
	return member
}
