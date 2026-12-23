package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func storedRun(t *testing.T, w *Workspace, id string, change func(*marshal.Run)) int64 {
	t.Helper()
	service := w.runtime.Marshal()
	record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, id)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(&record.Value)
		if record.Revision, err = service.Store.SetMarshalRun(t.Context(), service.ProjectID, id, record.Value, record.Revision); err != nil {
			t.Fatal(err)
		}
	}
	return record.Revision
}

// A changed plan that arrives while a worker runs waits, and Activity says so
// once. When that work has ended it does not wait any more.
func TestActivitySaysThatAChangedPlanWaits(t *testing.T) {
	const draft = `{"tasks":[{"id":"a","title":"Fix a typo","worker":"codex","mode":"governed","depends_on":[],"paths":["README.md"],"criteria":["The typo is fixed"],"checks":[{"command":"true","criteria":["The typo is fixed"]}],"instructions":"Fix the typo","expected_output":"README.md corrected"}]}`
	installPickerStubs(t, "codex")
	w, ctx := closeTestWorkspace(t)
	service := w.runtime.Marshal()
	plan, err := service.DraftFromProposal([]byte(draft), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartPlanningFromDraft(ctx, "RUN-open", "Fix a typo", plan, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	storedRun(t, w, "RUN-open", func(r *marshal.Run) {
		r.State = marshal.Dispatching
		r.Tasks[0].State = marshal.Dispatched
	})
	m := sessionRun(w, "RUN-open")
	root := w.providerRoot()
	path := filepath.Join(root, marshalDraftRelativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(draft), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if !w.draftMustWait(ctx, m, "RUN-open", "codex", root) {
			t.Fatal("the changed plan does not wait for the worker")
		}
	}
	if n := strings.Count(ruleActivity(w), planChangeWaitsLine); n != 1 {
		t.Fatalf("Activity says %d times that the plan waits:\n%s", n, ruleActivity(w))
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the waiting plan is gone: %v", err)
	}
	for _, state := range []marshal.TaskState{marshal.HandedIn, marshal.Accepted, marshal.Merged} {
		storedRun(t, w, "RUN-open", func(r *marshal.Run) { r.Tasks[0].State = state })
	}
	if w.draftMustWait(ctx, m, "RUN-open", "codex", root) {
		t.Fatal("the changed plan still waits after the work has ended")
	}
}

// When a new goal's plan was taken as a run of its own, the terminal closes the
// run it replaces and Activity says where the earlier work is. A run that cannot
// be closed stays open and Activity says how to close it.
func TestTheReplacedRunIsClosedAfterTheImport(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*marshal.Run)
		want   marshal.RunState
		line   string
	}{
		{"stopped", nil, marshal.Closed, "The earlier run was closed without delivering: the new goal has its own run. "},
		{"not yet started", func(r *marshal.Run) { r.State = marshal.Approved }, marshal.Approved,
			"The earlier run is still open. To close it without delivering, type /marshal close when the new run has ended."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, ctx := closeTestWorkspace(t)
			closeTestRun(t, w, ctx, "RUN-old", marshal.Verifying)
			if tc.change != nil {
				storedRun(t, w, "RUN-old", tc.change)
			}
			closeTestRun(t, w, ctx, "RUN-new", marshal.Drafting)
			m := sessionRun(w, "RUN-new")
			w.afterDraftImported(ctx, m, w.runtime.Marshal(), "RUN-old", "RUN-new")
			if got := closeTestState(t, w, ctx, "RUN-old"); got.State != tc.want {
				t.Fatalf("the replaced run is %s", got.State)
			}
			if got := closeTestState(t, w, ctx, "RUN-new"); got.State != marshal.Drafting {
				t.Fatalf("the new run is %s", got.State)
			}
			if !strings.Contains(ruleActivity(w), tc.line) {
				t.Fatalf("Activity does not say it:\n%s", ruleActivity(w))
			}
		})
	}
}

// Stop on a run that is paused already says that nothing was running and leaves
// the run as it is.
func TestStopOnAPausedRunChangesNothing(t *testing.T) {
	w, ctx := closeTestWorkspace(t)
	closeTestRun(t, w, ctx, "RUN-paused", marshal.AwaitingUser)
	before := storedRun(t, w, "RUN-paused", func(r *marshal.Run) {
		r.Pause = &marshal.Pause{Code: marshal.CodeRunStalled, Reason: "the run stopped making progress", ResumeState: marshal.Reviewing, Action: marshal.PauseResume}
	})
	sessionRun(w, "RUN-paused")
	for range 2 {
		out, err := w.ExecuteCommand(ctx, "/stop")
		if err != nil || !strings.Contains(out, alreadyPausedAnswer) {
			t.Fatalf("/stop on a paused run: %q %v", out, err)
		}
	}
	if after := storedRun(t, w, "RUN-paused", nil); after != before {
		t.Fatalf("/stop changed the run: revision %d, then %d", before, after)
	}
}
