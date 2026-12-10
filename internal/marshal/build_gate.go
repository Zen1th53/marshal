package marshal

import (
	"slices"
	"strings"
)

// DoesNotCompile is the one line "order-N does not compile: <first error>"
// while the task's current result is a hand-in that failed Marshal's own
// build gate, and "" otherwise.
func (t Task) DoesNotCompile() string {
	if t.BuildFailure == "" || t.BuildFailureCommit != t.ResultCommit || t.State != HandedIn && t.State != Accepted {
		return ""
	}
	return t.PlanTaskID + " does not compile: " + t.BuildFailure
}

// BuildGateRecorded reports whether the gate reached a verdict on the task's
// current result commit.
func (t Task) BuildGateRecorded() bool {
	return t.ResultCommit != "" && t.BuildGateCommit == t.ResultCommit
}

// BuildNoteLine is the gate's line that does not refuse the merge: that the
// build could not be checked, or that the project did not build before the
// task either. It is empty once the result commit has changed.
func (t Task) BuildNoteLine() string {
	if t.BuildNote == "" || t.BuildNoteCommit != t.ResultCommit || t.State != HandedIn && t.State != Accepted {
		return ""
	}
	return t.BuildNote
}

// BuildUnclearPrefix starts the gate's note when it could not judge the build.
const BuildUnclearPrefix = "could not check that it compiles: "

// BuildGateLine is Marshal's own compile gate as one line for the task card,
// read from the gate's record for the task's current result commit:
// "Marshal: compiles ✓", "Marshal: does not compile" or "Marshal: could not
// check (<reason>)". It is empty when Marshal did not build that commit (a
// project that is not a Go project, no record yet, or a newer result), and
// stays after the merge.
func (t Task) BuildGateLine() string {
	c := t.ResultCommit
	if c == "" {
		return ""
	}
	switch {
	case t.BuildFailure != "" && t.BuildFailureCommit == c:
		return "Marshal: does not compile"
	case t.BuildNote != "" && t.BuildNoteCommit == c:
		if reason, ok := strings.CutPrefix(t.BuildNote, BuildUnclearPrefix); ok {
			return "Marshal: could not check (" + reason + ")"
		}
		if t.BuildJudgedCommit == c {
			// The project did not build before the task either, and it still
			// does not: never a tick.
			return "Marshal: does not compile"
		}
	case t.BuildJudgedCommit == c && t.BuildGateCommit == c:
		return "Marshal: compiles ✓"
	}
	return ""
}

// CarryBuildGate copies the gate's record from the task it replaces, so an
// edit of a handed-in task cannot switch the gate off.
func (t *Task) CarryBuildGate(from Task) {
	t.BuildFailure, t.BuildFailureCommit = from.BuildFailure, from.BuildFailureCommit
	t.BuildGateCommit, t.BuildJudgedCommit = from.BuildGateCommit, from.BuildJudgedCommit
	t.BuildNote, t.BuildNoteCommit = from.BuildNote, from.BuildNoteCommit
	t.OwnerCheckCommand, t.OwnerCheckCommit = from.OwnerCheckCommand, from.OwnerCheckCommit
	t.OwnerCheckState, t.OwnerCheckLine = from.OwnerCheckState, from.OwnerCheckLine
}

// The states of the check the owner set on a built task.
const (
	OwnerCheckRunning = "running"
	OwnerCheckPassed  = "passed"
	OwnerCheckFailed  = "failed"
	OwnerCheckNotRun  = "not run"
)

// OwnerCheckOutcome is how the owner's check ended on the task's current
// result commit: "" when it is not recorded for that exact commit and for the
// check the task has now.
func (t Task) OwnerCheckOutcome() string {
	if t.OwnerCheckState == "" || t.ResultCommit == "" || t.OwnerCheckCommit != t.ResultCommit ||
		!slices.ContainsFunc(t.Checks, func(c Check) bool { return c.Command == t.OwnerCheckCommand }) {
		return ""
	}
	return t.OwnerCheckState
}

// OwnerCheckText is the one line that says how the owner's check ended on
// the task's result ("" when nothing is recorded for it).
func (t Task) OwnerCheckText() string {
	if t.State != HandedIn && t.State != Accepted {
		return ""
	}
	text := "your check " + t.OwnerCheckCommand
	switch t.OwnerCheckOutcome() {
	case OwnerCheckRunning:
		return text + " is running on its result"
	case OwnerCheckPassed:
		if t.DoesNotCompile() != "" {
			// A passing check never reads as green on code that does not build.
			return text + " passed, but the code does not compile"
		}
		return text + " passed on its result"
	case OwnerCheckFailed:
		return text + " failed on its result: " + t.OwnerCheckLine
	case OwnerCheckNotRun:
		return text + " did not run on its result: " + t.OwnerCheckLine
	}
	return ""
}

// DoesNotCompileAction says what the owner does with a hand-in that does not
// compile: it is never offered for merge.
func DoesNotCompileAction(taskID string) string {
	return "tell the Marshal to send " + taskID + " back (/marshal return " + taskID + " <reason>) or drop it (/marshal drop " + taskID + ")"
}
