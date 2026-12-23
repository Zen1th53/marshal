package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// reviewPrompt runs one review turn against a stand-in CLI and returns the
// prompt the Marshal model was given.
func reviewPrompt(t *testing.T, control marshal.Control) string {
	t.Helper()
	dir := t.TempDir()
	promptFile := filepath.Join(dir, "prompt")
	script := "#!/bin/sh\nprintf '%s' \"$2\" > " + promptFile + "\n" +
		`printf '%s' '{"session_id":"s","structured_output":{"Verdict":"accept","Reviewer":"marshal","Reasons":[],"EvidenceRefs":[]}}'` + "\n"
	binary := filepath.Join(dir, "claude")
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cli := &MarshalCLI{Provider: "claude", Binary: binary, Dir: dir}
	task := marshal.Task{ArchitectureContext: "ARCHITECTURE FOR THIS TASK: api owns internal/api; api depends on store", PlanTaskID: "a", Instructions: "wrap the handler", Criteria: []string{"output exists"}, Files: []string{"output.txt"}}
	handin := marshal.HandIn{
		FilesTouched:    []string{"output.txt"},
		RuntimeObserved: []marshal.CommandRecord{{Command: "worker CLI", Output: `{"result":"output written"}`}},
		CheckResults:    []marshal.CheckResult{{Command: "test -f output.txt", Criteria: task.Criteria, Passed: true}},
	}
	if _, err := cli.Review(requiredMarshalTestContext(t, cli), task, handin, control); err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(prompt)
}

// Since v0.9.14 ("A review returns work only against the task's own
// criteria") the control level no longer changes the review rule: at either
// level a reviewer may return work only for a failed criterion, a failed
// check, a quoted confirmed requirement or an unsafe defect, and a departure
// from the instructions is not a return reason by itself.
func TestMarshalReviewPromptIsTheSameAtEveryControlLevel(t *testing.T) {
	for _, control := range []marshal.Control{marshal.ControlStrict, marshal.ControlFree} {
		prompt := reviewPrompt(t, control)
		if !strings.Contains(prompt, "Blockers are limited to a failed criterion") || !strings.Contains(prompt, "wrap the handler") {
			t.Fatalf("%s review prompt: %s", control, prompt)
		}
		if strings.Contains(prompt, "departure from the instructions") {
			t.Fatalf("%s review prompt still returns for a departure from the instructions: %s", control, prompt)
		}
	}
}

func TestMarshalReviewBriefNamesHandInAndAcceptanceBasis(t *testing.T) {
	for _, control := range []marshal.Control{marshal.ControlFree, marshal.ControlStrict} {
		prompt := reviewPrompt(t, control)
		for _, want := range []string{"worker's own output is hand-in evidence", "not native history", "HandIn.CheckResults from Marshal’s runtime check on this hand-in are the evidence of record", "missing pasted check output", `\"result\":\"output written\"`, `"Passed":true`, "output exists"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s brief missing %q: %s", control, want, prompt)
			}
		}
	}
}

func TestArchitectureReviewerPromptIncludesSlice(t *testing.T) {
	prompt := reviewPrompt(t, marshal.ControlFree)
	for _, want := range []string{"ARCHITECTURE FOR THIS TASK", "api depends on store", "ArchitectureVerdict", "ArchitectureMismatches", "explicitly set ArchitectureVerdict to conforms", "Apply the same blocker rule to architecture findings", "file:part"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestReviewDownstreamRequirement(t *testing.T) {
	const subject = "Document the flag in README.md"
	code := marshal.Task{PlanTaskID: "code", Files: []string{"wc.py"}, Criteria: []string{subject}}
	docs := marshal.Task{PlanTaskID: "docs", State: marshal.Queued, Files: []string{"README.md"}, DependsOn: []string{"code"}}
	h := marshal.HandIn{ResultCommit: strings.Repeat("a", 40)}
	for _, tc := range []struct {
		name, kind, path      string
		dependent, wantAccept bool
	}{
		{"requirement", "requirement", "README.md", true, true},
		{"criterion", "criterion", "README.md", true, true},
		{"unowned", "criterion", "other", true, false},
		{"own file", "criterion", "wc.py", true, false},
		{"independent supplier", "criterion", "README.md", false, false},
		{"safety", "safety", "README.md", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := docs
			if !tc.dependent {
				other.DependsOn = nil
			}
			b := marshal.ReviewBlocker{Kind: tc.kind, Subject: subject, Reason: "missing change", EvidenceRef: "result:" + h.ResultCommit}
			if tc.kind == "safety" {
				b.Subject = "data loss"
			}
			r := marshal.Review{Verdict: marshal.VerdictReturn, MissingTask: "docs", MissingPath: tc.path, Blockers: []marshal.ReviewBlocker{b}}
			scopeRunReview(marshal.Run{Tasks: []marshal.Task{code, other}}, &r, code, h, reviewSource{Requirements: []string{subject}})
			if (r.Verdict == marshal.VerdictAccept) != tc.wantAccept || tc.wantAccept && len(r.Notes) == 0 {
				t.Fatalf("review: %+v", r)
			}
		})
	}
}
