package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// An acceptance record may say the checks passed only when every check of
// the hand-in ran and exited zero: a check that exited non-zero is recorded
// as failed, and one that did not run or could not run as not run.
func TestHandInChecksPassedOnlyWhenEveryCheckRanAndExitedZero(t *testing.T) {
	check := func(passed bool) []marshal.CheckResult {
		return []marshal.CheckResult{{Command: "go build ./...", Passed: passed}}
	}
	observed := func(exit int) []marshal.CommandRecord {
		return []marshal.CommandRecord{{Command: "worker step", ExitCode: 0}, {Command: "go build ./...", ExitCode: exit, Output: "out"}}
	}
	for _, tc := range []struct {
		name string
		h    marshal.HandIn
		want string
	}{
		{"every check exited zero", marshal.HandIn{CheckResults: check(true), RuntimeObserved: observed(0)}, AcceptedChecksPassed},
		{"the check exited 1", marshal.HandIn{CheckResults: check(false), RuntimeObserved: observed(1)}, AcceptedChecksFailed},
		{"a recorded exit 1 outweighs a result marked passed", marshal.HandIn{CheckResults: check(true), RuntimeObserved: observed(1)}, AcceptedChecksFailed},
		{"a result marked failed with no observed command", marshal.HandIn{CheckResults: check(false)}, AcceptedChecksFailed},
		{"the build skipped its checks", marshal.HandIn{RuntimeObserved: observed(0)[:1]}, AcceptedChecksNotRun},
		{"the command was not found", marshal.HandIn{CheckResults: check(false), RuntimeObserved: observed(127)}, AcceptedChecksNotRun},
		{"the check could not start", marshal.HandIn{CheckResults: check(false), RuntimeObserved: observed(-1)}, AcceptedChecksNotRun},
	} {
		if got := handInChecks(tc.h); got != tc.want {
			t.Errorf("%s: recorded %q, want %q", tc.name, got, tc.want)
		}
	}
	// A check the owner set after the build did not run on the hand-in.
	passed := marshal.HandIn{CheckResults: check(true), RuntimeObserved: observed(0)}
	same := marshal.Task{Checks: []marshal.Check{{Command: "go build ./..."}}}
	edited := marshal.Task{Checks: []marshal.Check{{Command: "go test ./..."}}}
	if got := taskHandInChecks(same, passed); got != AcceptedChecksPassed {
		t.Errorf("the task's own check passed: recorded %q", got)
	}
	if got := taskHandInChecks(edited, passed); got != AcceptedChecksNotRun {
		t.Errorf("a check changed after the build: recorded %q, want %q", got, AcceptedChecksNotRun)
	}
	if got := taskHandInChecks(edited, marshal.HandIn{CheckResults: check(false), RuntimeObserved: observed(1)}); got != AcceptedChecksFailed {
		t.Errorf("a failed hand-in check stays failed: recorded %q", got)
	}
}

func TestRepairSkippedBrowserCheckNotRun(t *testing.T) {
	const cmd = "python3 -m unittest"
	task := marshal.Task{Checks: []marshal.Check{{Command: cmd}}}
	h := marshal.HandIn{CheckResults: []marshal.CheckResult{{Command: cmd, Passed: true}}, RuntimeObserved: []marshal.CommandRecord{{Command: cmd, Output: "OK (skipped=1)"}}}
	if _, state, _ := handInCheckOutcome(task, h, false); state != marshal.OwnerCheckNotRun {
		t.Fatal(state)
	}
	data := map[string]any{}
	recordAcceptedChecks(data, marshal.Run{}, task, h)
	if data[AcceptedChecksKey] != AcceptedChecksNotRun {
		t.Fatal(data)
	}
}

func TestFailureAfterSkippedCheck(t *testing.T) {
	task := marshal.Task{Checks: []marshal.Check{{Command: "browser"}, {Command: "unit"}}}
	h := marshal.HandIn{CheckResults: []marshal.CheckResult{{Command: "browser", Passed: true}, {Command: "unit"}}, RuntimeObserved: []marshal.CommandRecord{{Command: "browser", Output: "1 skipped"}, {Command: "unit", ExitCode: 1}}}
	if cmd, state, _ := handInCheckOutcome(task, h, false); cmd != "unit" || state != marshal.OwnerCheckFailed || handInChecks(h) != AcceptedChecksFailed {
		t.Fatalf("%s %s %s", cmd, state, handInChecks(h))
	}
}
