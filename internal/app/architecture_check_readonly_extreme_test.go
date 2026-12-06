//go:build !governed

package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The open `marshal architecture check` uses (ClientOnly, KnowledgeReadOnly)
// takes no lifecycle ownership, the only condition under which opening runs
// recovery, and a check through it leaves a journaled merge journaled and
// unpublished.
func TestReadOnlyOpenTakesNoOwnershipAndLeavesAJournaledMerge(t *testing.T) {
	r, s := reviewedFixture(t)
	crash := injectKillPoint(s, "merge", "worktree")
	if err := s.Merge(t.Context(), "run-arch", "s1"); !errors.Is(err, crash) {
		t.Fatalf("fault not reached: %v", err)
	}
	branch := "refs/heads/" + integrationBranch("run-arch", loadArchRun(t, s))
	before := gitTest(t, s.Repository, "rev-parse", branch)
	root := r.ProjectRoot()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	check, err := OpenWithOptions(t.Context(), root, Options{ClientOnly: true, KnowledgeReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	// Recovery runs only under lifecycle ownership; the check never takes it.
	if check.ownerLock != nil {
		t.Fatal("the read-only open took lifecycle ownership")
	}
	report, err := check.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil || report.Status == archconform.Unchecked {
		t.Fatalf("check: %+v %v", report.Status, err)
	}
	row, err := check.Store().GetMarshalRun(t.Context(), check.ProjectID(), "run-arch")
	if err != nil {
		t.Fatal(err)
	}
	if err := check.Close(); err != nil {
		t.Fatal(err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", branch); got != before {
		t.Fatalf("a read-only check moved the integration branch to %s", got)
	}
	if row.Value.Operation == nil {
		t.Fatal("a read-only check settled the journaled merge")
	}
}

// Whole-tree checks are kept by commit and contract: a repeated request on
// an unchanged HEAD reads nothing again, and another contract is its own
// entry. The cache is bounded.
func TestWholeTreeChecksAreKeptByCommitAndContract(t *testing.T) {
	r, _ := checkRuntime(t, explicitWith(true))
	first, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil || again.Commit != first.Commit || len(r.architectureReports.order) != 1 {
		t.Fatalf("repeat: %d entries, %v", len(r.architectureReports.order), err)
	}
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	draft := accepted.Contract
	draft.Components = append([]projectcontext.Component(nil), draft.Components...)
	draft.Components[0].Responsibility += " (draft)"
	if _, err := r.checkArchitectureConformance(t.Context(), draft, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if len(r.architectureReports.order) != 2 {
		t.Fatalf("a draft contract shared the accepted contract's entry: %d", len(r.architectureReports.order))
	}
	var c architectureReportCache
	for i := 0; i < architectureReportCacheSize+3; i++ {
		c.put(string(rune('a'+i)), archconform.Report{})
	}
	if len(c.reports) != architectureReportCacheSize {
		t.Fatalf("cache holds %d reports", len(c.reports))
	}
	if _, ok := c.get("a"); ok {
		t.Fatal("the oldest report was not evicted")
	}
}

func loadArchRun(t *testing.T, s *MarshalService) marshal.Run {
	t.Helper()
	run, _, err := s.load(t.Context(), "run-arch")
	if err != nil {
		t.Fatal(err)
	}
	return run
}
