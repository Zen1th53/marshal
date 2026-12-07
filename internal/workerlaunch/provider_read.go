package workerlaunch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

const (
	providerOutputLimit = 1 << 20
	providerWaitDelay   = 200 * time.Millisecond
)

// ErrProviderOutputLimit means the CLI produced more output than Marshal reads.
var ErrProviderOutputLimit = errors.New("provider output exceeded the size limit")

// ReadProvider runs a noninteractive CLI read. The caller sets a deadline on
// ctx. On failure the captured output is still available for classifiers, such
// as sign-in detection, but it should not be shown verbatim.
func ReadProvider(ctx context.Context, env []string, combined bool, binary string, args ...string) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("provider read requires a deadline")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	bounded := exec.CommandContext(runCtx, binary, args...)
	if env == nil {
		env = os.Environ()
	}
	bounded.Env = append(append([]string(nil), env...), "NO_COLOR=1", "TERM=dumb", "CI=1", "GIT_TERMINAL_PROMPT=0")
	bounded.WaitDelay = providerWaitDelay
	output := providerOutput{cancel: cancel}
	bounded.Stdout = &output
	if combined {
		bounded.Stderr = &output
	}
	err := RunProviderProbe(bounded)
	if output.full {
		return output.buffer.Bytes(), ErrProviderOutputLimit
	}
	if ctx.Err() != nil {
		return output.buffer.Bytes(), ctx.Err()
	}
	return output.buffer.Bytes(), err
}

// RunProviderProbe runs a short-lived probe and cleans up its process group
// even when the leader exits successfully with helpers still running.
func RunProviderProbe(cmd *exec.Cmd) error {
	configureProviderGroup(cmd)
	cleanup, err := Start(cmd)
	if err != nil {
		return err
	}
	defer cleanup()
	err = cmd.Wait()
	if cmd.Cancel != nil {
		_ = cmd.Cancel()
	}
	return err
}

type providerOutput struct {
	buffer bytes.Buffer
	cancel context.CancelFunc
	full   bool
}

func (out *providerOutput) Write(p []byte) (int, error) {
	remaining := providerOutputLimit - out.buffer.Len()
	if len(p) > remaining {
		_, _ = out.buffer.Write(p[:remaining])
		out.full = true
		out.cancel()
		return 0, ErrProviderOutputLimit
	}
	return out.buffer.Write(p)
}
