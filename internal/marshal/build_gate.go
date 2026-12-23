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

// Why a hand-in has no check verdict by the owner's own choice.
const (
	CheckNoneReason     = "no check set"
	CheckOmittedByOwner = "checks skipped (--skip-tests)"
	// CheckStoppedByOwner is a check that ran when the owner pressed Stop.
	CheckStoppedByOwner = "stopped by you"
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

// CheckStatus is how the task's check ended on its current result, for every
// surface: the state (OwnerCheckPassed, OwnerCheckFailed, OwnerCheckNotRun or
// OwnerCheckRunning; "" while the task has no hand-in) and, for a failure or a
// check that did not run, the reason. A task with no check, or one built with
// --skip-tests, says so as "not run": a missing check is never a pass.
func (t Task) CheckStatus() (state, reason string) {
	if t.State != HandedIn && t.State != Accepted {
		return "", ""
	}
	return t.resultCheckStatus()
}

func (t Task) resultCheckStatus() (state, reason string) {
	if !slices.ContainsFunc(t.Checks, func(c Check) bool {
		return strings.TrimSpace(c.Command) != "" && strings.TrimSpace(c.Command) != "true"
	}) {
		// An order given without a check carries the stand-in `true`.
		return OwnerCheckNotRun, CheckNoneReason
	}
	if o := t.OwnerCheckOutcome(); o != "" {
		return o, t.OwnerCheckLine
	}
	if t.HandInChecksOmitted {
		return OwnerCheckNotRun, CheckOmittedByOwner
	}
	if t.OwnerCheckState == "" {
		// A hand-in recorded before the outcome was kept: still one verdict.
		return OwnerCheckNotRun, "no result recorded"
	}
	return OwnerCheckNotRun, "it did not run on this result"
}

// CheckOmittedReason is why no check ran on the hand-in when the owner chose
// that: none is set, or the build skipped it. It is empty otherwise.
func (t Task) CheckOmittedReason() string {
	if state, reason := t.CheckStatus(); state == OwnerCheckNotRun && (reason == CheckNoneReason || reason == CheckOmittedByOwner) {
		return reason
	}
	return ""
}

// CheckLine is the check's outcome as the words every surface uses:
// "your check passed", "check failed: <first line>" or "check not run:
// <reason>"; "" while the task has no hand-in.
func (t Task) CheckLine() string {
	return checkLine(t.CheckStatus())
}

// ResultCheckLine also describes a retained result after a review return.
func (t Task) ResultCheckLine() string { return checkLine(t.resultCheckStatus()) }

func checkLine(state, reason string) string {
	switch state {
	case OwnerCheckPassed:
		return "your check passed"
	case OwnerCheckFailed:
		return "check failed: " + reason
	case OwnerCheckNotRun:
		return "check not run: " + reason
	case OwnerCheckRunning:
		return "your check is running"
	}
	return ""
}

// CheckPassed reports that the check ran and passed on the task's result.
func (t Task) CheckPassed() bool {
	state, _ := t.CheckStatus()
	return state == OwnerCheckPassed
}

// OwnerCheckedMergeEligible identifies a saved result whose own check passed,
// or could not run where that holds nothing back.
// The runtime still verifies that it is an actual hand-in for this attempt.
func (t Task) OwnerCheckedMergeEligible() bool {
	// A passing check cannot stand in for required review.
	if !ManualSafeguardsOptional && t.State != Accepted {
		return false
	}
	if t.WaitForTask != "" {
		return false
	}
	switch t.State {
	case HandedIn, Accepted, Returned, Reassigned, Escalated:
		status, reason := t.resultCheckStatus()
		return (status == OwnerCheckPassed || status == OwnerCheckNotRun && reason == CheckSkippedReason || !NotRunCheckBlocks && t.CheckCouldNotRun()) && (t.BuildFailure == "" || t.BuildFailureCommit != t.ResultCommit)
	default:
		return false
	}
}

// CheckNotPassed reports that the task has a hand-in whose check did not pass:
// it failed, did not run (or there is none), or is still running.
func (t Task) CheckNotPassed() bool {
	state, _ := t.CheckStatus()
	return state != "" && state != OwnerCheckPassed
}

// CheckFailedLine is the one line for a hand-in whose check failed: never
// offered for merge. It is empty when the check did not fail.
func (t Task) CheckFailedLine() string {
	if state, _ := t.CheckStatus(); state != OwnerCheckFailed {
		return ""
	}
	return t.PlanTaskID + ": " + t.CheckLine() + " — not offered for merge: " + CheckFailedAction(t.PlanTaskID)
}

// CheckFailedAction says what the owner does with a hand-in whose check failed.
func CheckFailedAction(taskID string) string {
	return "fix it (/marshal build " + taskID + "), change the check (/marshal edit " + taskID + " check …) or drop it"
}

// CheckNotRunAction recommends the next way to get a verdict on the result.
func (t Task) CheckNotRunAction() string {
	state, reason := t.CheckStatus()
	if state != OwnerCheckNotRun {
		return ""
	}
	edit := " (/marshal edit " + t.PlanTaskID + " check …)"
	retry := edit
	if !ManualSafeguardsOptional {
		edit = " (/marshal amend <reason>)"
		retry = ""
	}
	switch {
	case reason == CheckSkippedReason:
		return "run the skipped tests to confirm the result"
	case reason == CheckNoneReason:
		return "set a check" + edit
	case reason == CheckOmittedByOwner:
		return "run the skipped check" + retry
	case reason == CheckStoppedByOwner:
		return "run it again" + retry
	case reason == "no result recorded" || reason == "it did not run on this result":
		return "run the check on this result" + retry
	case strings.HasPrefix(reason, "check timed out"):
		return "use a faster check" + edit
	case strings.HasPrefix(reason, CheckOutputTooLargeReason):
		return "reduce the check output" + edit
	case strings.Contains(reason, "changed the tested source"):
		return "use a check that leaves the source unchanged" + edit
	case strings.Contains(reason, "is not a command"), strings.Contains(reason, "was not found (exit 127)"):
		return "make the command available or change the check" + edit
	case strings.Contains(reason, "runner") && strings.Contains(reason, "unavailable"):
		return "restore the check runner and retry" + retry
	case strings.HasPrefix(reason, "prepare check checkout"):
		return "fix the checkout error and retry" + retry
	default:
		return "resolve the reported error and retry the check" + retry
	}
}

// CheckNotRunLine reports the cause and next step for a missing check verdict.
// Where the hand-in can be merged without one, it says that too.
func (t Task) CheckNotRunLine() string {
	line := t.checkNotRunLine()
	if line == "" || !ManualSafeguardsOptional || t.CheckMergeRefusedLine() != "" || t.DoesNotCompile() != "" || t.WaitForTask != "" || t.PlanCheckRecheck {
		return line
	}
	merge := " (/marshal merge " + t.PlanTaskID + ")"
	if _, reason := t.CheckStatus(); reason == CheckNoneReason {
		return line + ", or merge it as it is" + merge
	}
	return line + ", or merge it as it is" + merge + "; the merge runs the check"
}

func (t Task) checkNotRunLine() string {
	if action := t.CheckNotRunAction(); action != "" {
		return t.PlanTaskID + ": " + t.CheckLine() + " — " + action
	}
	return ""
}

// CheckMergeRefusedLine identifies a recorded check execution problem that
// should be addressed before offering a merge.
func (t Task) CheckMergeRefusedLine() string {
	if t.OwnerCheckOutcome() != OwnerCheckNotRun {
		return ""
	}
	switch _, reason := t.CheckStatus(); reason {
	case CheckNoneReason, CheckOmittedByOwner, "no result recorded", "it did not run on this result", CheckSkippedReason, CheckStoppedByOwner:
		// A check that ran and reported skipped tests exited 0: the
		// receipt says "not run", and the merge stays the owner's call.
		return ""
	}
	if !NotRunCheckBlocks && t.CheckCouldNotRun() {
		return ""
	}
	return t.checkNotRunLine()
}

// DoesNotCompileAction says what the owner does with a hand-in that does not
// compile: it is never offered for merge.
func DoesNotCompileAction(taskID string) string {
	return "tell the Marshal to send " + taskID + " back (/marshal return " + taskID + " <reason>) or drop it (/marshal drop " + taskID + ")"
}
