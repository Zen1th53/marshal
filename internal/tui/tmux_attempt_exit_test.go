package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A worker's exit is a hand-in that waits for review, never a completed
// task. Failures and approval waits keep their own wording, and the attempt
// is named so a later attempt's exit is not taken for a repeat.
func TestTmuxWorkerExitReportsPendingReview(t *testing.T) {
	state, message := taskExitAnnouncement("T-1", 2, "", false, nil, false, "", nil)
	if state != "handed_in" || !strings.Contains(message, "Task T-1 attempt 2 handed in") || !strings.Contains(message, "waits for review") {
		t.Fatalf("clean exit: %q %q", state, message)
	}
	if strings.Contains(message, "completed.") || strings.Contains(message, " done") {
		t.Fatalf("clean exit announced as complete: %q", message)
	}
	if alertIsProblem(state) {
		t.Fatal("a hand-in waiting for review is reported as a problem")
	}
	if first, _ := taskExitAnnouncement("T-1", 1, "", false, nil, false, "", nil); first != state {
		t.Fatal("attempts change the exit state")
	}
	if _, m1 := taskExitAnnouncement("T-1", 1, "", false, nil, false, "", nil); m1 == message {
		t.Fatal("two attempts share one exit message")
	}
	if state, message = taskExitAnnouncement("T-1", 1, "", false, errors.New("boom"), true, "", nil); state != "failed" || !strings.Contains(message, "failed: boom") {
		t.Fatalf("failed exit: %q %q", state, message)
	}
	if state, message = taskExitAnnouncement("T-1", 1, "", false, nil, true, "not signed in", nil); state != "failed" || !strings.Contains(message, "failed: not signed in") {
		t.Fatalf("auth exit: %q %q", state, message)
	}
	if state, _ = taskExitAnnouncement("T-1", 1, "A-1", true, errors.New("waiting"), true, "", nil); state != "waiting" {
		t.Fatalf("approval wait: %q", state)
	}
}

func TestTaskExitAnnouncementFailedCheckIsHandIn(t *testing.T) {
	state, message := taskExitAnnouncement("T-1", 1, "", false, nil, false, "", []string{"check could not run: python -m unittest -v test_calc (exit 127)"})
	if state != "handed_in" || !strings.Contains(message, "check could not run: python -m unittest -v test_calc (exit 127)") {
		t.Fatalf("state %q message %q", state, message)
	}
	for _, bad := range []string{"failed.", "review", "merge"} {
		if strings.Contains(message, bad) {
			t.Fatalf("message %q mentions %q", message, bad)
		}
	}
	if state, _ = taskExitAnnouncement("T-1", 1, "", false, nil, true, "", nil); state != "failed" {
		t.Fatalf("state %q", state)
	}
}

func TestFailedCheckExits(t *testing.T) {
	check := marshal.CheckResult{Command: "python -m unittest -v test_calc"}
	rec := func(cmd string, code int) marshal.CommandRecord {
		return marshal.CommandRecord{Command: cmd, ExitCode: code}
	}
	cases := []struct {
		name       string
		handin     marshal.HandIn
		err        error
		wantFailed bool
		wantChecks int
	}{
		{"check exit 127", marshal.HandIn{ResultCommit: "c", RuntimeObserved: []marshal.CommandRecord{rec("claude", 0), rec(check.Command, 127)}, CheckResults: []marshal.CheckResult{check}}, nil, false, 1},
		{"cli exit 1", marshal.HandIn{ResultCommit: "c", RuntimeObserved: []marshal.CommandRecord{rec("claude", 1), rec(check.Command, 0)}, CheckResults: []marshal.CheckResult{check}}, nil, true, 0},
		{"no result commit", marshal.HandIn{RuntimeObserved: []marshal.CommandRecord{rec("claude", 0), rec(check.Command, 1)}, CheckResults: []marshal.CheckResult{check}}, nil, true, 0},
		{"error", marshal.HandIn{ResultCommit: "c", RuntimeObserved: []marshal.CommandRecord{rec("claude", 0), rec(check.Command, 127)}, CheckResults: []marshal.CheckResult{check}}, errors.New("x"), true, 0},
		{"command differs", marshal.HandIn{ResultCommit: "c", RuntimeObserved: []marshal.CommandRecord{rec("claude", 0), rec("other", 2)}, CheckResults: []marshal.CheckResult{check}}, nil, true, 0},
	}
	for _, c := range cases {
		failed, checks := failedCheckExits(c.handin, c.err)
		if failed != c.wantFailed || len(checks) != c.wantChecks {
			t.Errorf("%s: got %v %v", c.name, failed, checks)
		}
	}
}
