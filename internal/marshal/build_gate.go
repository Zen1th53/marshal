package marshal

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

// CarryBuildGate copies the gate's record from the task it replaces, so an
// edit of a handed-in task cannot switch the gate off.
func (t *Task) CarryBuildGate(from Task) {
	t.BuildFailure, t.BuildFailureCommit = from.BuildFailure, from.BuildFailureCommit
	t.BuildGateCommit = from.BuildGateCommit
	t.BuildNote, t.BuildNoteCommit = from.BuildNote, from.BuildNoteCommit
}

// DoesNotCompileAction says what the owner does with a hand-in that does not
// compile: it is never offered for merge.
func DoesNotCompileAction(taskID string) string {
	return "tell the Marshal to send " + taskID + " back (/marshal return " + taskID + " <reason>) or drop it (/marshal drop " + taskID + ")"
}
