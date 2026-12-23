package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A changed plan keeps what the owner did in a task's folder: the task that is
// built with the new plan still starts from it.
func TestChangedPlanKeepsTheOwnersWork(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 2)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	buildChange(t, s, "a")
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	work := marshal.OwnerWork{Commit: "c0ffee", Folders: []marshal.OwnerFolder{{Path: "/synthetic/folder", BaseCommit: run.BaseCommit}}}
	b := taskIndex(run, "b")
	run.Tasks[b].OwnerWork = &work
	if err := s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	changed := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	if _, err := s.StartPlanningFromDraft(ctx, "run", "write", changed, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"a": false, "b": true, "c": false} {
		got := run.Tasks[taskIndex(run, id)].OwnerWork
		if (got != nil) != want {
			t.Errorf("%s has the owner's work %+v", id, got)
		} else if want && (got.Commit != work.Commit || len(got.Folders) != 1 || got.Folders[0] != work.Folders[0]) {
			t.Errorf("%s has %+v, want %+v", id, *got, work)
		}
	}
}
