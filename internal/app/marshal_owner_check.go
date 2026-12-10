package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// ownerCheckTimeout bounds the owner's check on a built task, like the build
// gate: the default edition's check timeout is none.
var ownerCheckTimeout = 10 * time.Minute

// beginOwnerCheck records, for the task's exact result commit, that the check
// the owner just set is running, and runs it in the background outside the
// run's writer lock. It reports whether a check was started. The caller holds
// the run's writer lock.
func (s *MarshalService) beginOwnerCheck(ctx context.Context, runID, taskID, command string) bool {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return false
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].ResultCommit == "" || (run.Tasks[i].State != marshal.HandedIn && run.Tasks[i].State != marshal.Accepted) {
		return false
	}
	commit := run.Tasks[i].ResultCommit
	t := &run.Tasks[i]
	t.OwnerCheckCommand, t.OwnerCheckCommit, t.OwnerCheckState, t.OwnerCheckLine = command, commit, marshal.OwnerCheckRunning, ""
	if err := s.save(ctx, runID, run, rev); err != nil {
		return false
	}
	task := *t
	bg := context.WithoutCancel(ctx)
	go func() {
		state, line := s.runOwnerCheck(bg, runID, task, command, commit)
		s.finishOwnerCheck(bg, runID, taskID, command, commit, state, line)
	}()
	return true
}

// runOwnerCheck runs the command in the task's worktree at its recorded
// result, with the runner and timeout the merge uses for a task's check: a
// governed task runs it in the sandbox or not at all.
func (s *MarshalService) runOwnerCheck(ctx context.Context, runID string, t marshal.Task, command, commit string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, ownerCheckTimeout)
	defer cancel()
	if t.Mode == marshal.Governed {
		if s.GovernedCheck == nil {
			return marshal.OwnerCheckNotRun, "the governed check runner is unavailable"
		}
		ctx = driver.WithCheckRunner(ctx, func(ctx context.Context, dir, command string) marshal.CommandRecord {
			return s.GovernedCheck(ctx, runID, t.PlanTaskID, t.Worker, dir, command)
		})
	}
	record := driver.RunCheck(ctx, s.Repository, commit, command, ownerCheckTimeout)
	line := firstBuildErrorLine(redactWorkerDiagnostic(record.Output))
	switch {
	case record.ExitCode == 0:
		return marshal.OwnerCheckPassed, ""
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return marshal.OwnerCheckNotRun, "it did not finish within " + strconv.Itoa(int(ownerCheckTimeout/time.Minute)) + " minutes"
	case record.CheckCouldNotRun():
		if line == "" {
			line = "it could not run"
		}
		return marshal.OwnerCheckNotRun, line
	}
	if line == "" {
		line = "exit " + strconv.Itoa(record.ExitCode)
	}
	return marshal.OwnerCheckFailed, line
}

// finishOwnerCheck records the outcome under the run's writer lock, only for
// the same result commit and the same check: a task that was rebuilt, edited
// or merged meanwhile keeps what it has.
func (s *MarshalService) finishOwnerCheck(ctx context.Context, runID, taskID, command, commit, state, line string) {
	writer := s.runWriter(runID)
	// A long step may hold the writer: wait for it, a bounded while.
	var locked bool
	for deadline := time.Now().Add(ownerCheckTimeout); !locked && time.Now().Before(deadline); {
		locked = lockManualRun(ctx, writer)
	}
	if !locked {
		return
	}
	defer writer.mu.Unlock()
	for attempt := 0; attempt < 5; attempt++ {
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return
		}
		i := taskIndex(run, taskID)
		if i < 0 {
			return
		}
		t := &run.Tasks[i]
		if t.ResultCommit != commit || t.OwnerCheckCommand != command || t.OwnerCheckCommit != commit || t.OwnerCheckState != marshal.OwnerCheckRunning {
			return
		}
		t.OwnerCheckState, t.OwnerCheckLine = state, strings.TrimSpace(line)
		if err := s.save(ctx, runID, run, rev); !errors.Is(err, model.ErrConflict) {
			return
		}
	}
}
