package vm

import (
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// CutOffNote is the task row's short state for a build that was cut off.
const CutOffNote = "interrupted"

// CutOff is a Manual build whose Marshal ended before the build did: the
// program was killed, closed or replaced by a newer version. Every surface
// takes its words from here.
type CutOff struct {
	// Kept is the checkout of the cut-off build, "" when none was kept.
	Kept string
	// Unsure is set while Marshal cannot tell whether the worker ended.
	Unsure bool
}

// CutOffBuild reads whether task's newest build was cut off from the saved
// attempts, newest first. root shortens the kept path. It is nil once a newer
// build was ordered or the task moved on.
func CutOffBuild(task marshal.Task, attempts []marshal.ManualAttempt, root string) *CutOff {
	if task.ResultCommit != "" || task.State != marshal.Queued && task.State != marshal.Dispatched {
		return nil
	}
	for _, a := range attempts {
		if a.Stage != "build" || a.TaskID != task.PlanTaskID {
			continue
		}
		if a.Finished.IsZero() || a.Outcome != marshal.ManualInterrupted {
			return nil
		}
		kept := a.KeptCheckout()
		if rel, err := filepath.Rel(root, kept); kept != "" && root != "" && err == nil && filepath.IsLocal(rel) {
			kept = rel
		}
		return &CutOff{Kept: kept, Unsure: task.State == marshal.Dispatched}
	}
	return nil
}

// Ask is what the owner reads on the line that waits for them.
func (c CutOff) Ask(task string) string {
	return strings.TrimSpace(task + " build was interrupted: build it again")
}

// AskContinue is Ask for an Auto run, which goes on as a whole.
func (c CutOff) AskContinue(task string) string {
	return strings.TrimSpace(task + " build was interrupted: say “continue” to go on with the run")
}

// Label is the task row's reason, with where to look at what is left.
func (c CutOff) Label() string {
	label := "the build was interrupted: build it again"
	if c.Unsure {
		label = "the build was interrupted; Marshal cannot tell whether its worker ended"
	}
	if kept := c.KeptLine(); kept != "" {
		label += " · " + kept
	}
	return label
}

// KeptLine names the kept checkout, "" for none.
func (c CutOff) KeptLine() string {
	if c.Kept == "" {
		return ""
	}
	return "its files are kept in " + c.Kept
}
