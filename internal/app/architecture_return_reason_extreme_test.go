//go:build !governed

package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The return reason of the architecture check names the use that is not
// allowed and says that rewriting cannot fix a link the architecture does
// not have; a file outside the task gets its own advice instead.
func TestArchitectureReturnReasonNamesTheUseAndWhatRewritingCannotFix(t *testing.T) {
	s, dir := wordCountRuntime(t)
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "bin/run.js", "const { countWords } = require('../index.js');\n")
	gitTest(t, dir, "add", "bin/run.js")
	gitTest(t, dir, "commit", "-m", "cli: use the library")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	err := s.architectureHandIn(t.Context(), marshal.Task{PlanTaskID: "cli", BaseCommit: base, Components: []string{"cli"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"bin/run.js"}})
	if err == nil {
		t.Fatal("a use with no link in the architecture was not returned")
	}
	reason := err.Error()
	for _, want := range []string{
		"bin/run.js in part cli uses part count-words (../index.js)",
		"the architecture declares no cli → count-words dependency",
		"rewriting the code cannot fix this, because the architecture itself lacks the link",
		"instead of handing the same use in again",
		"Only the Marshal can change the architecture",
		"owner's Accept",
	} {
		if !strings.Contains(reason, want) {
			t.Errorf("the return reason lacks %q:\n%s", want, reason)
		}
	}
	if strings.Contains(reason, "in the browser") {
		t.Errorf("the return reason sends the owner to the browser only:\n%s", reason)
	}
	if findings, missingLink, ok := architectureReturnFindings([]string{"tests failed", reason}); !ok || !missingLink || !strings.HasPrefix(findings, "bin/run.js in part cli uses part count-words") || strings.Contains(findings, "What to do") {
		t.Fatalf("findings read back from the reason = %q, missing link %v, ok %v", findings, missingLink, ok)
	}
	// Another refusal of the same hand-in is joined in front of it.
	if findings, missingLink, ok := architectureReturnFindings([]string{errors.Join(errors.New("the hand-in names no test"), errors.New(reason)).Error()}); !ok || !missingLink || !strings.HasPrefix(findings, "bin/run.js in part cli uses part count-words") {
		t.Fatalf("findings read back from a joined reason = %q, missing link %v, ok %v", findings, missingLink, ok)
	}

	// A file outside the task is the worker's to undo: no talk of a link.
	err = s.architectureHandIn(t.Context(), marshal.Task{PlanTaskID: "docs", BaseCommit: base, Components: []string{"tests"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"index.js"}})
	if err == nil || !strings.Contains(err.Error(), "index.js belongs to part count-words, outside this task's parts (tests)") || !strings.Contains(err.Error(), "undo that change") || strings.Contains(err.Error(), "lacks the link") {
		t.Fatalf("err = %v", err)
	}
	if _, missingLink, ok := architectureReturnFindings([]string{err.Error()}); !ok || missingLink {
		t.Fatalf("an outside-task return read as a missing link: %v %v", missingLink, ok)
	}
}

// The live trial: the run stopped with only "reached its rework limit"
// after the architecture check had returned the task twice for a link the
// architecture did not have. The stop now says which use it was and that
// the architecture, not the code, has to change; a stop after ordinary
// returns reads as before.
func TestReworkStopAfterArchitectureReturnsSaysWhy(t *testing.T) {
	finding := "test/topWords.test.js in part test-top-words uses part count-words (../index.js), but the architecture declares no test-top-words → count-words dependency"
	architecture := formatArchitectureConformanceError([]architectureBlock{{finding, "undeclared_dependency"}}).Error()
	for _, tc := range []struct{ name, reason string }{{"architecture", architecture}, {"review", "redo"}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := reworkFixture(t)
			setMarshalReview(s, marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal", Reasons: []string{tc.reason}})
			reworkAttempt(t, s)
			run, rev, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			bindProcess05ForTest(t, s, &run)
			run.Process05Parallel = true
			run.Settings.ReworkLimit = 1
			run.Tasks[0].Mode = marshal.Governed
			if err := s.save(t.Context(), "run", run, rev); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Review(t.Context(), "run", "a", knownCharge()); err != nil {
				t.Fatal(err)
			}
			run, _, err = s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			p := run.Pause
			if p == nil || p.Code != marshal.CodeGovernedRework || p.Action != marshal.PauseUsePlan || p.TaskID != "a" {
				t.Fatalf("pause = %+v", p)
			}
			next := strings.Join(p.Resolutions, " ")
			if !strings.Contains(next, "/marshal reassign a") {
				t.Fatalf("the stop lost its way on: %q", next)
			}
			if tc.name == "review" {
				if p.Reason != "Task a reached its rework limit." || len(p.Resolutions) != 2 || p.Resolutions[1] != reworkDropResolution("a") {
					t.Fatalf("a stop after ordinary returns changed: %q %q", p.Reason, p.Resolutions)
				}
				return
			}
			for _, want := range []string{"the architecture check returned task a", "not a failed test or review", finding, "Rewriting the code cannot fix this if the task needs that use: the architecture lacks the link"} {
				if !strings.Contains(p.Reason, want) {
					t.Errorf("the pause line lacks %q: %q", want, p.Reason)
				}
			}
			if strings.Contains(p.Reason, "rework limit") || strings.Contains(p.Reason, "What to do") || strings.Contains(p.Reason, "\n") {
				t.Errorf("the pause line: %q", p.Reason)
			}
			if !strings.HasPrefix(p.Resolutions[0], "Tell the Marshal what to change (y)") || !strings.Contains(p.Resolutions[0], "adds the missing link in a revised architecture and you accept the revision") {
				t.Errorf("the first way on: %q", p.Resolutions[0])
			}
		})
	}
}
