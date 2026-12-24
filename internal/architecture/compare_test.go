package architecture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProblemsAreFollowed(t *testing.T) {
	p := open(t, nil)
	m := handMap(t, p)
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if _, found, err := p.LastReport(t.Context()); found || err != nil {
		t.Errorf("a report before a comparison: %v", err)
	}
	extra := filepath.Join(p.folder, "web/extra.ts")
	if err := os.WriteFile(extra, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Conform(t.Context(), ""); err != nil || r.Matches {
		t.Fatalf("%+v %v", r, err)
	}
	all, err := p.Problems()
	if err != nil || len(all) != 1 || all[0].State != ProblemOpen || all[0].Finding.File != "web/extra.ts" {
		t.Fatalf("%+v %v", all, err)
	}
	if err := p.PlanProblem(all[0].ID, true); err != nil {
		t.Fatal(err)
	}

	// After a restart.
	p, err = New().Open(Needs{Folder: p.folder, Keep: p.keep})
	if err != nil {
		t.Fatal(err)
	}
	r, found, err := p.LastReport(t.Context())
	if err != nil || !found || r.Matches || r.Old || len(r.Findings) != 1 || r.Made.IsZero() {
		t.Errorf("%+v %v %v", r, found, err)
	}
	if all, _ = p.Problems(); len(all) != 1 || all[0].State != ProblemPlanned {
		t.Errorf("%+v", all)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if r, _, _ = p.LastReport(t.Context()); !r.Old {
		t.Error("a file is gone, and the report still counts as new")
	}
	if _, err := p.Conform(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if all, _ = p.Problems(); len(all) != 1 || all[0].State != ProblemFixed || all[0].Until.IsZero() {
		t.Errorf("%+v", all)
	}
	if p.PlanProblem(all[0].ID, true) == nil {
		t.Error("planned what is fixed")
	}
	if err := os.WriteFile(extra, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Conform(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if all, _ = p.Problems(); len(all) != 1 || all[0].State != ProblemOpen {
		t.Errorf("it is back: %+v", all)
	}
}
