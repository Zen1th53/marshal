package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestFailedCheckOutputCarriesRuntimeFailure(t *testing.T) {
	long := strings.Repeat("noise\n", 1000) + "cache_test.go:42: got 3 entries, want 2"
	h := marshal.HandIn{
		CheckResults: []marshal.CheckResult{
			{Command: "go vet ./...", Passed: true},
			{Command: "go test ./internal/api", Passed: false},
		},
		RuntimeObserved: []marshal.CommandRecord{
			{Command: "go vet ./...", ExitCode: 0, Output: "ok"},
			{Command: "go test ./internal/api", ExitCode: 1, Output: long},
		},
	}
	got := failedCheckOutput(h)
	if len(got) != 1 {
		t.Fatalf("failed checks = %q", got)
	}
	if !strings.HasPrefix(got[0], "$ go test ./internal/api (exit 1)\n...") || !strings.HasSuffix(got[0], "cache_test.go:42: got 3 entries, want 2") || len(got[0]) > failedCheckTailBytes+64 {
		t.Fatalf("failed check output not bounded to its tail: %q", got[0])
	}
	brief := MarshalTaskBrief(marshal.Task{PlanTaskID: "T1", Checks: []marshal.Check{{Command: "go test ./internal/api"}}}, BriefContext{FailedChecks: got})
	if !strings.Contains(brief, "cache_test.go:42: got 3 entries, want 2") {
		t.Fatalf("rework brief lacks the failure output:\n%s", brief)
	}
}

func TestFitWorkerBriefCompactsFailedCheckOutputLast(t *testing.T) {
	task := marshal.Task{PlanTaskID: "T1"}
	bc := BriefContext{FailedChecks: []string{strings.Repeat("f", marshalWorkerBriefBytes)}}
	got, err := fitWorkerBrief(task, bc, MarshalTaskBrief, marshalWorkerBriefBytes)
	if err != nil || len(got) > marshalWorkerBriefBytes || !strings.Contains(got, "newest stored hand-in") {
		t.Fatalf("oversized failing output not compacted: len=%d err=%v", len(got), err)
	}
}

func TestReviewPromptIsAdversarialAndActionable(t *testing.T) {
	prompt := (&MarshalCLI{}).marshalReviewPrompt(marshal.Task{PlanTaskID: "T1"}, marshal.HandIn{}, marshal.ControlFree)
	for _, want := range []string{"Review this hand-in and return a JSON verdict.", "Look for defects", "file:line", "the criterion it breaks"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("review prompt lacks %q", want)
		}
	}
}
