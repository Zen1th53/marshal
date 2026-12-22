package vm

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// TaskCheck is how a task's own check ended, for every screen. The terminal
// Console, the Board and the Web read this one projection: a check is passed,
// failed, running or not run, and one that did not run always says why.
type TaskCheck struct {
	State  string // one of marshal.OwnerCheck…; "" while there is no result
	Reason string // why it failed or did not run
}

// CheckOf projects the check of task t. A merged task says only what did not
// run, at its merge or on the hand-in that was merged.
func CheckOf(t marshal.Task) TaskCheck {
	if t.State == marshal.Merged {
		if len(t.MergeChecksNotRun) > 0 {
			return TaskCheck{State: marshal.OwnerCheckNotRun, Reason: strings.Join(t.MergeChecksNotRun, "; ")}
		}
		if t.MergeCheckSkipped {
			return TaskCheck{State: marshal.OwnerCheckNotRun, Reason: marshal.CheckSkippedReason}
		}
		if t.CheckCouldNotRun() {
			return TaskCheck{State: marshal.OwnerCheckNotRun, Reason: t.OwnerCheckLine}
		}
		return TaskCheck{}
	}
	state, reason := t.CheckStatus()
	return TaskCheck{State: state, Reason: reason}
}

// NotRunWords is "not run: <reason>" for a check that did not run, "" for any
// other. A check the owner did not set or left out is his own choice and is
// not repeated beside the task.
func (c TaskCheck) NotRunWords() string {
	if c.State != marshal.OwnerCheckNotRun || c.Reason == marshal.CheckNoneReason || c.Reason == marshal.CheckOmittedByOwner {
		return ""
	}
	return marshal.OwnerCheckNotRun + ": " + c.Reason
}

// Line is NotRunWords as a line of its own.
func (c TaskCheck) Line() string {
	if words := c.NotRunWords(); words != "" {
		return "check " + words
	}
	return ""
}

// FinalCheckNotRun is "check not run: <reason>" for the integrated checks of
// run that could not run, and "" when each of them ran.
func FinalCheckNotRun(run marshal.Run) string {
	if len(run.FinalChecksNotRun) == 0 {
		return ""
	}
	return TaskCheck{State: marshal.OwnerCheckNotRun, Reason: strings.Join(run.FinalChecksNotRun, "; ")}.Line()
}

// MergedCheckNotRun is "check not run: <reason>" for the first merged task of
// run whose check could not run, and "" when there is none. It speaks for a
// delivery that no final check followed.
func MergedCheckNotRun(run marshal.Run) string {
	for _, t := range run.Tasks {
		if t.State == marshal.Merged {
			if line := CheckOf(t).Line(); line != "" {
				return line
			}
		}
	}
	return ""
}

// SaysCheckNotRun reports that Work ends with the reason of a check that did
// not run, which a screen shows whole.
func (n NowLine) SaysCheckNotRun() bool {
	return strings.Contains(n.Work, "check "+marshal.OwnerCheckNotRun+": ")
}
