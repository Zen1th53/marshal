//go:build !governed

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// wordCountRuntime is a small Node project whose accepted architecture puts
// the library and both of its functions in index.js, with one test part per
// function that depends on that function only.
func wordCountRuntime(t *testing.T) (*MarshalService, string) {
	t.Helper()
	ctx := context.Background()
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(ctx, repo.Path(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	first, _ := requiredAcceptedContextFixture(t, r)
	next := first
	next.Components = []projectcontext.Component{
		{ID: "count-words", Responsibility: "Counts words", Parent: "library", Paths: []string{"index.js"}},
		{ID: "library", Responsibility: "The module", Paths: []string{"index.js"}},
		{ID: "test-count-words", Responsibility: "Tests countWords", Parent: "tests", Paths: []string{"test/countWords.test.js"}, Dependencies: []string{"count-words"}},
		{ID: "test-top-words", Responsibility: "Tests topWords", Parent: "tests", Paths: []string{"test/topWords.test.js"}, Dependencies: []string{"top-words"}},
		{ID: "tests", Responsibility: "The test suite", Paths: []string{"test"}},
		{ID: "top-words", Responsibility: "Ranks words", Parent: "library", Paths: []string{"index.js"}},
		{ID: "cli", Responsibility: "Command line", Paths: []string{"bin"}},
	}
	removed := first.Components[0]
	removed.Removed = true
	next.Components = append(next.Components, removed)
	acceptWatchContract(t, r, next, "word-count")
	dir := r.ProjectRoot()
	writeRepoFile(t, dir, "index.js", "'use strict';\nfunction countWords(text) { return text.trim().split(/\\s+/).length; }\nfunction topWords(text, n) { return []; }\nmodule.exports = { countWords, topWords };\n")
	writeRepoFile(t, dir, "test/countWords.test.js", "'use strict';\nconst { countWords } = require('../index.js');\n")
	gitTest(t, dir, "rm", "--cached", "--ignore-unmatch", "-r", ".")
	gitTest(t, dir, "add", "index.js", "test/countWords.test.js")
	gitTest(t, dir, "commit", "-m", "base")
	return &MarshalService{runtime: r, Repository: dir}, dir
}

// The live trial: a task that only added the test file of topWords was
// returned twice because index.js was read as countWords' file alone.
func TestHandInOfATestForAPartInASharedFileIsNotReturned(t *testing.T) {
	s, dir := wordCountRuntime(t)
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "test/topWords.test.js", "'use strict';\nconst test = require('node:test');\nconst assert = require('node:assert');\nconst { topWords } = require('../index.js');\n")
	gitTest(t, dir, "add", "test/topWords.test.js")
	gitTest(t, dir, "commit", "-m", "top-words-test: add the test")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "top-words-test", BaseCommit: base, Files: []string{"test/topWords.test.js"}}
	if err := s.architectureHandIn(t.Context(), task, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"test/topWords.test.js"}}); err != nil {
		t.Fatalf("a test that requires the module it tests was returned: %v", err)
	}
	// The task that writes the function is inside its part too, whether the
	// plan named the part or only the file.
	for _, task := range []marshal.Task{
		{PlanTaskID: "top-words", BaseCommit: base, Files: []string{"index.js"}},
		{PlanTaskID: "top-words", BaseCommit: base, Components: []string{"top-words"}},
	} {
		if err := s.architectureHandIn(t.Context(), task, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"index.js"}}); err != nil {
			t.Fatalf("index.js written by the top-words task was returned: %v", err)
		}
	}
	brief, _ := s.taskArchitecture(t.Context(), marshal.Task{Files: []string{"index.js"}})
	if !strings.Contains(brief, "Ranks words") || !strings.Contains(brief, "Counts words") {
		t.Fatalf("the brief of a task on the shared file does not show every part in it: %s", brief)
	}
	report, err := s.runtime.ArchitectureConformance(t.Context(), head)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 || strings.Join(report.UnimplementedParts, ",") != "cli" {
		t.Fatalf("findings = %v, unimplemented = %v; want none and only cli", report.Findings, report.UnimplementedParts)
	}
}

func TestHandInThatUsesASharedFileWithNoLinkIsStillReturned(t *testing.T) {
	s, dir := wordCountRuntime(t)
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "bin/run.js", "const { countWords } = require('../index.js');\n")
	gitTest(t, dir, "add", "bin/run.js")
	gitTest(t, dir, "commit", "-m", "cli: use the library")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "cli", BaseCommit: base, Components: []string{"cli"}}
	err := s.architectureHandIn(t.Context(), task, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"bin/run.js"}})
	if err == nil || !strings.Contains(err.Error(), "bin/run.js in part cli uses part count-words (../index.js)") || !strings.Contains(err.Error(), "index.js is shared by parts count-words, library, top-words") {
		t.Fatalf("err = %v", err)
	}
	// A test task that writes outside its part is still outside it.
	err = s.architectureHandIn(t.Context(), marshal.Task{PlanTaskID: "top-words-test", BaseCommit: base, Files: []string{"test/topWords.test.js"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"bin/run.js"}})
	if err == nil || !strings.Contains(err.Error(), "bin/run.js belongs to part cli, outside this task's parts (test-top-words)") {
		t.Fatalf("err = %v", err)
	}
}

func TestCompiledArchitectureRefusesSharedFileAndPassesTheTestOnlyHandIn(t *testing.T) {
	s, dir := wordCountRuntime(t)
	ctx := t.Context()
	accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Revision++
	next.SupersedesDigest = accepted.Digest
	next.RevisionReason = "Compile the word-count architecture"
	next = s.runtime.ExplicitDependencyDraft(ctx, next)
	if err := s.runtime.ValidateProjectContractSubmission(ctx, next); err == nil ||
		!strings.Contains(err.Error(), `path "index.js" is listed by two parts, "count-words" and "top-words"`) {
		t.Fatalf("shared compiled path was not refused by name: %v", err)
	}

	// One part owns the module and another owns its tests. The tests'
	// existing import gives the compiled contract the dependency it needs.
	next.Components = append([]projectcontext.Component(nil), next.Components...)
	for i := range next.Components {
		part := &next.Components[i]
		switch part.ID {
		case "library", "tests":
		default:
			part.Removed = true
			part.Dependencies = nil
		}
	}
	compiled, compilation := compileDraft(t, s.runtime, next)
	if err := s.runtime.ValidateCompiledProjectContract(ctx, compiled, compilation); err != nil {
		t.Fatalf("equivalent compiled layout could not be submitted: %v", err)
	}
	acceptWatchContract(t, s.runtime, compiled, "compiled-word-count")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	const testFile = "test/topWords.test.js"
	writeRepoFile(t, dir, testFile, "const { topWords } = require('../index.js');\n")
	gitTest(t, dir, "add", testFile)
	gitTest(t, dir, "commit", "-m", "add the top-words test")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "top-words-test", BaseCommit: base, Files: []string{testFile}}
	h := marshal.HandIn{ResultCommit: head, FilesTouched: []string{testFile}}
	if err := autoHandIn(t, s, task, h); err != nil {
		t.Fatalf("Auto returned a test-only hand-in: %v", err)
	}
	gate, err := s.runtime.checkArchitectureChange(ctx, dir, base, head)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("change gate = %v, %v", gate.Blocking, err)
	}
	report, err := s.runtime.ArchitectureConformance(ctx, head)
	if err != nil || report.Legacy || report.Status != archconform.Verified {
		t.Fatalf("compiled report = %+v, %v", report, err)
	}
}

// architectureHandIn is the hand-in gate's answer for t and h, as the
// enforce policy gives it: nil, or the return reason.
func (s *MarshalService) architectureHandIn(ctx context.Context, t marshal.Task, h marshal.HandIn) error {
	check, err := s.architectureHandInCheck(ctx, t, h, false)
	if err != nil || len(check.Blocking) == 0 {
		return err
	}
	return formatArchitectureConformanceError(check.Blocking)
}
