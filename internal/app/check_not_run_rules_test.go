package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The task's line names the check that matters most: one that failed, then one
// whose result does not count, one that could not run, and skipped tests.
func TestHandInNamesTheCheckThatMattersMost(t *testing.T) {
	type check struct {
		name  string
		state string
		// run is the record of the build, nil when the check did not run.
		run *marshal.CommandRecord
	}
	passed := check{"passed", marshal.OwnerCheckPassed, &marshal.CommandRecord{Output: "ok"}}
	skipped := check{"skipped", marshal.OwnerCheckNotRun, &marshal.CommandRecord{Output: "OK (skipped=1)"}}
	missing := check{"no-such-tool-xyz", marshal.OwnerCheckNotRun, &marshal.CommandRecord{ExitCode: 127, Output: "not found"}}
	timedOut := check{"slow", marshal.OwnerCheckNotRun, &marshal.CommandRecord{ExitCode: -1, Cut: marshal.CheckCutTimedOut}}
	changed := check{"changes", marshal.OwnerCheckNotRun, &marshal.CommandRecord{ExitCode: 1, Cut: marshal.CheckCutChangedSource}}
	never := check{"never", marshal.OwnerCheckNotRun, nil}
	failed := check{"fails", marshal.OwnerCheckFailed, &marshal.CommandRecord{ExitCode: 1, Output: "FAIL"}}
	for _, tc := range []struct {
		checks []check
		want   check
	}{
		{[]check{passed}, passed},
		{[]check{passed, skipped}, skipped},
		{[]check{skipped, missing}, missing},
		{[]check{skipped, timedOut, passed}, timedOut},
		{[]check{missing, timedOut}, missing}, // the first of its kind
		{[]check{missing, changed}, changed},
		{[]check{skipped, missing, never}, never},
		{[]check{never, missing, skipped, changed, failed}, failed},
		{[]check{failed, never, missing, skipped, changed}, failed},
	} {
		var task marshal.Task
		var h marshal.HandIn
		var names []string
		for _, c := range tc.checks {
			names = append(names, c.name)
			task.Checks = append(task.Checks, marshal.Check{Command: c.name})
			if c.run != nil {
				record := *c.run
				record.Command = c.name
				h.RuntimeObserved = append(h.RuntimeObserved, record)
				h.CheckResults = append(h.CheckResults, marshal.CheckResult{Command: c.name, Passed: record.ExitCode == 0})
			}
		}
		if command, state, line := handInCheckOutcome(task, h, false); command != tc.want.name || state != tc.want.state || (line == "") != (state == marshal.OwnerCheckPassed) {
			t.Errorf("%s: it names %q, %s, %q", strings.Join(names, ", "), command, state, line)
		}
	}
}

// A reviewer that calls a check broken which could not run holds the task back
// only where the edition needs every check to have run. A check that ran and
// that a reviewer calls broken always does.
func TestReviewThatCallsACheckBroken(t *testing.T) {
	task := marshal.Task{Checks: []marshal.Check{{Command: "missing"}, {Command: "slow"}, {Command: "fails"}}}
	h := marshal.HandIn{
		CheckResults: []marshal.CheckResult{{Command: "missing"}, {Command: "slow"}, {Command: "fails"}},
		RuntimeObserved: []marshal.CommandRecord{
			{Command: "missing", ExitCode: 127}, {Command: "slow", ExitCode: -1, Cut: marshal.CheckCutTimedOut}, {Command: "fails", ExitCode: 1},
		},
	}
	for command, held := range map[string]bool{"missing": marshal.NotRunCheckBlocks, "slow": marshal.NotRunCheckBlocks, "fails": true, "not in the plan": false} {
		for name, review := range map[string]marshal.Review{
			"the Marshal's review":   {Verdict: marshal.VerdictReturn, Reviewer: "marshal", BrokenCheck: command, Reasons: []string{"the check is wrong"}},
			"the independent review": {Verdict: marshal.VerdictAccept, Reviewer: "marshal", Independent: &marshal.IndependentReview{Verdict: marshal.VerdictEscalate, Reviewer: "other", BrokenCheck: command, Reasons: []string{"the check is wrong"}}},
		} {
			commands, reasons := reviewPlanCheckFindings(task, h, review)
			if got := len(commands) == 1 && commands[0] == command && len(reasons) == 1; got != held || !held && len(commands)+len(reasons) > 0 {
				t.Errorf("%s calls %q broken: held by %q for %q, want held = %v", name, command, commands, reasons, held)
			}
		}
	}
}

// A check of the merged result that could not run lets the merge go on, with its
// reason, except where every check must run. One that failed never does.
func TestMergeWithACheckThatCouldNotRun(t *testing.T) {
	const command = "test -f a.txt"
	for name, tc := range map[string]struct {
		record  marshal.CommandRecord
		reason  string
		refused bool
	}{
		"not found":     {marshal.CommandRecord{ExitCode: 127, Output: "tool: not found"}, "not found", marshal.NotRunCheckBlocks},
		"timed out":     {marshal.CommandRecord{ExitCode: -1, Cut: marshal.CheckCutTimedOut}, "timed out", marshal.NotRunCheckBlocks},
		"did not start": {marshal.CommandRecord{ExitCode: -1}, "could not run", marshal.NotRunCheckBlocks},
		"failed":        {marshal.CommandRecord{ExitCode: 1, Output: "FAIL"}, "", true},
		"passed":        {marshal.CommandRecord{}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			s, repo := marshalFixture(t, 1)
			var told []string
			s.RecordActivity = func(line string) { told = append(told, line) }
			s.GovernedCheck = func(context.Context, string, string, string, string, string) marshal.CommandRecord { return tc.record }
			task := marshal.Task{PlanTaskID: "a", Worker: "worker", Mode: marshal.Governed, Checks: []marshal.Check{{Command: command}}}
			in := &marshal.MergeIntent{Task: "a", Candidate: marshalGit(t, repo, "rev-parse", "HEAD")}
			why, err := s.checkMergeCandidate(t.Context(), "run", task, in)
			if err != nil || (why != "") != tc.refused {
				t.Fatalf("refused with %q, %v", why, err)
			}
			switch goesOn := tc.reason != "" && !tc.refused; {
			case !goesOn:
				if in.CheckSkipped || len(in.ChecksNotRun)+len(told) > 0 {
					t.Errorf("recorded as not run: %+v, Activity %q", in, told)
				}
			case !in.CheckSkipped || len(in.ChecksNotRun) != 1 || !strings.HasPrefix(in.ChecksNotRun[0], command+": ") || !strings.Contains(in.ChecksNotRun[0], tc.reason):
				t.Errorf("the merge recorded %q", in.ChecksNotRun)
			case len(told) != 1 || !strings.Contains(told[0], "check not run at the merge: "+in.ChecksNotRun[0]):
				t.Errorf("Activity says %q", told)
			}
		})
	}
}

// Without a go tool the merged result cannot be built. Where checks need not
// have run the merge goes on and is recorded as not built, never as built.
func TestMergedResultThatCannotBeBuilt(t *testing.T) {
	s, repo := marshalFixture(t, 1)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "m.go"), []byte("package m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo, "add", "go.mod", "m.go")
	marshalGit(t, repo, "commit", "-m", "a module")
	var told []string
	s.RecordActivity = func(line string) { told = append(told, line) }
	try := func() (*marshal.MergeIntent, bool, string) {
		t.Helper()
		in := &marshal.MergeIntent{Task: "a", Candidate: marshalGit(t, repo, "rev-parse", "HEAD")}
		built, refusal, err := s.checkMergeBuild(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		return in, built, refusal
	}
	if in, built, refusal := try(); !built || refusal != "" || len(in.ChecksNotRun) > 0 {
		t.Fatalf("with the go tool: built %v, %q, %q", built, refusal, in.ChecksNotRun)
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	onlyGit := t.TempDir()
	if err := os.Symlink(git, filepath.Join(onlyGit, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", onlyGit)
	in, built, refusal := try()
	if built {
		t.Fatal("a result that nobody built is called built")
	}
	if marshal.NotRunCheckBlocks {
		if !strings.Contains(refusal, "could not be built") || !strings.Contains(refusal, "go tool was not found") {
			t.Fatalf("the refusal is %q", refusal)
		}
		return
	}
	if refusal != "" || !in.CheckSkipped || len(in.ChecksNotRun) != 2 || !strings.Contains(in.ChecksNotRun[0], "go tool was not found") {
		t.Fatalf("refused %q, recorded %+v", refusal, in)
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "a: the merged result was not built: ") {
		t.Errorf("Activity says %q", told)
	}
}
