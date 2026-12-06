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

// Fault injection: a handed-in file whose imports cannot be read is never a
// pass. Auto returns the hand-in; Manual only records it.
func TestUnreadableImportsBlockAutoHandInOnly(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/q.py", unparsedStoreFile)
	gitTest(t, dir, "add", "internal/store/q.py")
	gitTest(t, dir, "commit", "-m", "unreadable imports")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "q", Components: []string{"store"}, BaseCommit: base}
	handIn := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/q.py"}}
	err := s.architectureHandIn(t.Context(), task, handIn)
	if err == nil || !strings.Contains(err.Error(), "internal/store/q.py: imports could not be read") {
		t.Fatalf("an unreadable import section passed an Auto hand-in: %v", err)
	}
	if _, err := s.architectureHandInForRun(t.Context(), marshal.Run{}, task, handIn); err == nil {
		t.Fatal("Auto run hand-in passed")
	}
	outcome, err := s.architectureHandInForRun(t.Context(), manualRun(), task, handIn)
	if err != nil || !outcome.RecordOnly || len(outcome.Findings) == 0 {
		t.Fatalf("Manual: outcome %+v, err %v", outcome, err)
	}
	// The same file at a staged merge is refused, Auto only.
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gate.Blocking, "\n"), "internal/store/q.py: imports could not be read") {
		t.Fatalf("merge gate passed an unreadable import section: %+v", gate.Blocking)
	}
	// Once the file reads, the hidden import is an ordinary forbidden use.
	writeRepoFile(t, dir, "internal/store/q.py", "X = 1\nfrom internal.api import h\n")
	gitTest(t, dir, "commit", "-am", "readable")
	fixed := gitTest(t, dir, "rev-parse", "HEAD")
	err = s.architectureHandIn(t.Context(), task, marshal.HandIn{BaseCommit: base, ResultCommit: fixed, FilesTouched: []string{"internal/store/q.py"}})
	if err == nil || !strings.Contains(err.Error(), "part store uses part api") || strings.Contains(err.Error(), "could not be read") {
		t.Fatalf("readable file: %v", err)
	}
}

// The gates read the same languages as the engine, whatever the case of the
// extension.
func TestGatesReadEveryEngineLanguage(t *testing.T) {
	got := architectureCodeFiles([]string{"web/App.TSX", "web/x.svelte", "a/b.MTS", "docs/x.md", "lib/y.rs", ".marshal/z.go"})
	if strings.Join(got, ",") != "a/b.MTS,web/App.TSX,web/x.svelte" {
		t.Fatalf("code files = %v", got)
	}
	for file, want := range map[string]bool{"src/lib.rs": true, "web/App.TSX": true, "docs/x.go": false, "src/lib_test.go": false, "README.md": false} {
		if architectureProductionSource(file) != want {
			t.Errorf("production source %s = %v", file, !want)
		}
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
