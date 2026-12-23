//go:build linux

package driver

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

func TestNativeNormalCompletionTerminatesDescendants(t *testing.T) {
	task, tree := newTask(t)
	// A worker's environment leaves GORACE out, so with the race detector its
	// supervisor sleeps a second when it ends.
	processcheck.CompletionWithin(t, 5*time.Second, func(script string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		n := Native{Provider: "test", Binary: "/bin/sh", Args: func(Request) []string { return []string{"-c", script} }, Parse: parseNone}
		req, err := n.prepare(ctx, Request{Task: task, Worktree: tree, Brief: "test"})
		if err != nil {
			return err
		}
		// Launch, plus the setting of the race detector: a worker does not
		// inherit it, and the supervisor is this test program.
		h, err := n.launch(ctx, req, append(cleanWorkerEnv(workerenv.Host(os.Environ())), "GORACE="+os.Getenv("GORACE")))
		if err != nil {
			return err
		}
		<-h.done
		if h.runErr != nil || h.observed.ExitCode != 0 {
			return fmt.Errorf("completion: %v, exit %d", h.runErr, h.observed.ExitCode)
		}
		return nil
	})
}
