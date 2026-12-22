//go:build !governed && (linux || darwin)

package worker

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/model"
)

// The supervisor reports a worker that a signal ended as exit 128+signal.
// The governed sandbox on Linux reports its own code instead.
func TestSupervisedWorkerSignalIsAnInterruption(t *testing.T) {
	for signal, want := range map[string]model.WorkerInterruption{"KILL": model.WorkerCrash, "HUP": model.LostSession} {
		result, err := New(30*time.Second, time.Second, 4096).Run(t.Context(), adapter.Command{Path: "/bin/sh", Args: []string{"-c", "kill -" + signal + " $$; sleep 5"}})
		if err != nil || result.Interruption != want {
			t.Errorf("%s: %+v, %v", signal, result, err)
		}
	}
}
