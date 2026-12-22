//go:build unix

package driver

import (
	"os/exec"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

// setProcessGroup makes cancellation stop everything the worker started. A
// worker CLI starts children of its own; stopping only the parent would leave
// them editing the worktree. The supervisor is asked first, because it cleans
// up itself; what is left after that is killed together with it, never the
// supervisor alone. Call it after the command has been wrapped.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		supervisor, identityErr := processgroup.Identify(cmd)
		// An accepted signal proves that the PID was still this command's when
		// its identity was read.
		if err := processgroup.Stop(cmd); err != nil {
			return err
		}
		if identityErr != nil || supervisor.PID == 0 {
			return nil
		}
		_, err := processgroup.StopOwned(supervisor, processgroup.StopOptions{Grace: time.Second})
		return err
	}
}
