//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// unparsedStoreFile hides a forbidden store -> api import behind a
// triple-quoted string that never ends, so what the file uses is unknown.
const unparsedStoreFile = "X = 1\n\"\"\"never closed\nfrom internal.api import h\n"

// Unreadable imports are a hand-in finding and block Auto delivery.
func TestUnreadableImportsWarnAtHandInAndBlockDelivery(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := conformanceMarshalService(t, r, dir, marshal.ReviewPolicy{}, false)
	run := approveArchitectureFixture(t, s, "run-arch", true)
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/q.py", unparsedStoreFile)
	gitTest(t, dir, "add", "internal/store/q.py")
	gitTest(t, dir, "commit", "-m", "unreadable imports")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "q", Components: []string{"store"}, BaseCommit: base}
	handIn := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/q.py"}}
	err := autoHandIn(t, s, task, handIn)
	if err == nil || !strings.Contains(err.Error(), "internal/store/q.py: imports could not be read") {
		t.Fatalf("an unreadable import section passed an Auto hand-in: %v", err)
	}
	if outcome, err := s.architectureHandInForRun(t.Context(), run, task, handIn); err != nil || outcome.Policy != marshal.ConformanceWarn || len(outcome.Findings) == 0 {
		t.Fatalf("Auto hand-in was not advisory: %+v %v", outcome, err)
	}
	if _, err := s.architectureDeliveryGateEdition(t.Context(), marshal.Run{BaseCommit: base}, head); err == nil {
		t.Fatal("Auto delivered with unreadable imports")
	}
	outcome, err := s.architectureHandInForRun(t.Context(), manualRun(), task, handIn)
	if err != nil || !outcome.RecordOnly || len(outcome.Findings) == 0 {
		t.Fatalf("Manual: outcome %+v, err %v", outcome, err)
	}
	// The whole change has the same undecided import.
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gate.Blocking, "\n"), "internal/store/q.py: imports could not be read") {
		t.Fatalf("merge gate passed an unreadable import section: %+v", gate.Blocking)
	}
	// Once the file reads, the hidden import is an ordinary forbidden use.
	writeRepoFile(t, dir, "internal/store/q.py", "X = 1\nfrom internal.api import h\n")
	// The import names a Python module the commit holds; a Python import of
	// a directory with no Python in it is not a use.
	writeRepoFile(t, dir, "internal/api/h.py", "")
	gitTest(t, dir, "add", "internal/api/h.py")
	gitTest(t, dir, "commit", "-am", "readable")
	fixed := gitTest(t, dir, "rev-parse", "HEAD")
	err = autoHandIn(t, s, task, marshal.HandIn{BaseCommit: base, ResultCommit: fixed, FilesTouched: []string{"internal/store/q.py"}})
	if err == nil || !strings.Contains(err.Error(), "part store uses part api") || strings.Contains(err.Error(), "could not be read") {
		t.Fatalf("readable file: %v", err)
	}
}

// The gates read the same languages as the engine, whatever the case of the
// extension, and skip the non-source trees the whole-tree check skips. A
// build or dot-directory can hold real code, so its imports are read.
func TestGatesReadEveryEngineLanguage(t *testing.T) {
	got := architectureCodeFiles([]string{"web/App.TSX", "web/x.svelte", "a/b.MTS", "docs/x.md", "lib/y.rs", ".marshal/z.go", "pkg/testdata/broken.go", "vendor/v/v.go", "web/node_modules/m/i.js", ".github/x.py", "build/gen.ts"})
	if strings.Join(got, ",") != ".github/x.py,a/b.MTS,build/gen.ts,web/App.TSX,web/x.svelte" {
		t.Fatalf("code files = %v", got)
	}
}

// The gates and the whole-tree check hold the same files to the ownership
// rule: what a merge lets through leaves no new unowned failure in the tree,
// and what the tree skips (a broken parser fixture under testdata) does not
// return the work.
func TestGateAndTreeAgreeOnOwnership(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	base := gitTest(t, dir, "rev-parse", "HEAD")
	tree := func(commit string) int {
		report, err := r.ArchitectureCheck(t.Context(), commit)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range report.Findings {
			if f.Kind == archconform.KindUnowned {
				n++
			}
		}
		return n
	}
	before := tree(base)
	writeRepoFile(t, dir, "internal/api/h_test.go", "package api\n")
	writeRepoFile(t, dir, "internal/api/testdata/broken.go", "package broken\nimport (\n")
	writeRepoFile(t, dir, "vendor/x/x.go", "package x\n")
	gitTest(t, dir, "add", "-A", "internal", "vendor")
	gitTest(t, dir, "commit", "-m", "tests and fixtures")
	clean := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, clean)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("owned test and skipped fixtures blocked: %+v %v", gate.Blocking, err)
	}
	if got := tree(clean); got != before {
		t.Fatalf("a passing change left %d new unowned failures in the tree", got-before)
	}
	writeRepoFile(t, dir, "tests/helper.py", "X = 1\n")
	gitTest(t, dir, "add", "tests/helper.py")
	gitTest(t, dir, "commit", "-m", "unowned helper")
	unowned := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err = r.checkArchitectureChange(t.Context(), dir, base, unowned)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "tests/helper.py belongs to no part") {
		t.Fatalf("an unowned helper the tree fails on passed the gate: %+v %v", gate.Blocking, err)
	}
	if tree(unowned) != before+1 {
		t.Fatal("the tree does not hold the helper to the ownership rule either")
	}
}

// The Web badge follows the whole-tree status: a legacy contract's
// undeclared uses are undecided there (PARTIAL), and become DRIFTED once the
// contract enforces dependencies.
func TestBadgeFollowsTheWholeTreeStatus(t *testing.T) {
	r, _ := checkRuntime(t, func(*projectcontext.Contract) {})
	report, err := r.ArchitectureConformance(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if report.EnforcesDependencies || report.Status != archconform.Partial || len(report.Findings) == 0 {
		t.Fatalf("legacy report = %+v", report)
	}
	snapshot, err := r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Drift == nil || snapshot.Drift.State != architectureworkspace.DriftPartial || snapshot.Drift.HeadFindings != 0 {
		t.Fatalf("legacy badge = %+v", snapshot.Drift)
	}
	enforced, _ := checkRuntime(t, explicitWith(false))
	if snapshot, err = enforced.ArchitectureWorkspace(t.Context()); err != nil {
		t.Fatal(err)
	}
	if snapshot.Drift == nil || snapshot.Drift.State != architectureworkspace.DriftDrifted || snapshot.Drift.HeadFindings != 1 {
		t.Fatalf("explicit badge = %+v", snapshot.Drift)
	}
	if check, err := enforced.ArchitectureCheck(t.Context(), "HEAD"); err != nil || check.Status != archconform.Drifted {
		t.Fatalf("CLI status = %+v %v", check.Status, err)
	}
}
