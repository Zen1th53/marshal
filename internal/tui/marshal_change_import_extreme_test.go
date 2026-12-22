//go:build linux && !governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func writeChangePack(t *testing.T, root string, ids ...string) {
	t.Helper()
	pack := filepath.Join(root, app.MarshalPackRelativePath)
	files := map[string]string{"REQUIREMENTS.md": "# Requirements\n- test\n", "00_INDEX.md": "| task | worker |\n"}
	for _, id := range ids {
		files["tasks/"+id+".md"] = id + " note\n"
	}
	for name, data := range files {
		path := filepath.Join(pack, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func changeDraft(tasks ...string) []byte {
	return []byte(`{"tasks":[` + strings.Join(tasks, ",") + `]}`)
}

const (
	changeTaskOne = `{"id":"T1","title":"task 1","criteria":["Every required policy is loaded"],"paths":["src/policy.txt"],"depends_on":[],"worker":"codex","mode":"governed","checks":[{"command":"true","criteria":["Every required policy is loaded"]}],"instructions":"write a"}`
	changeTaskTwo = `{"id":"T2","title":"task 2","criteria":["Every required policy is loaded"],"paths":["src/change.txt"],"depends_on":["T1"],"worker":"codex","mode":"governed","checks":[{"command":"true","criteria":["Every required policy is loaded"]}],"instructions":"write b"}`
)

// The owner changes the goal while the merged work waits for Deliver. The
// Marshal's new draft, taken by the draft watcher's import, stays on the run:
// it used to start another run from the target branch and leave the first one
// open behind it.
func TestChangeBeforeDeliveryImportsIntoTheSameRun(t *testing.T) {
	w, _, cfg, _, goal := nativePlanningFixture(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(roleCLI("codex-cli 0.159.2")+"exit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	nativePlanningVerifiedCodex(t, w)
	ctx, root := t.Context(), w.runtime.ProjectRoot()
	// A goal the owner confirms carries the digest of the request.
	goal.RequestDigest = "sha256:request"
	if err := w.store.SaveGoalContract(ctx, goal, goal.Revision); err != nil {
		t.Fatal(err)
	}
	goal.Revision++
	read := func() {
		memoryChild(t, root, &cfg).call(t, "marshal_project_contract_context", map[string]any{}, true)
	}
	read()
	service := w.runtime.Marshal()
	first, err := service.DraftFromProposal(changeDraft(changeTaskOne), "codex")
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-change"
	run, err := w.persistNativePlanningDraft(ctx, "codex", service, runID, first, marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	record, err := w.store.GetMarshalRun(ctx, w.projectID, runID)
	if err != nil {
		t.Fatal(err)
	}
	// The state after the merge: the delivery card waits.
	run = record.Value
	run.State, run.ApprovalScopeDigest = marshal.Verifying, "sha256:approved"
	run.Tasks[0].ResultCommit = run.BaseCommit
	revision := record.Revision
	for _, state := range []marshal.TaskState{marshal.Dispatched, marshal.HandedIn, marshal.Accepted, marshal.Merged} {
		run.Tasks[0].State = state
		if revision, err = w.store.SetMarshalRun(ctx, w.projectID, runID, run, revision); err != nil {
			t.Fatal(err)
		}
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.runID, m.service, m.provider = runID, service, "codex"
	m.pending = &marshalAmendment{}
	m.mu.Unlock()
	m.holdMu.Lock()
	m.heldRunID, m.held = runID, map[string]bool{"T1": true}
	m.holdMu.Unlock()
	w.change.mu.Lock()
	w.change.card = &changeCard{runID: runID, applying: true, ownerApplied: true}
	w.change.mu.Unlock()

	// Changing the goal keeps its ID and raises its revision.
	goal.DesiredOutcome += ", with the change"
	if err := w.store.SaveGoalContract(ctx, goal, goal.Revision); err != nil {
		t.Fatal(err)
	}
	read()
	writeChangePack(t, root, "T1", "T2")
	if !w.importWatchedMarshalDraft(ctx, m, runID, "codex", changeDraft(changeTaskOne, changeTaskTwo)) {
		inbox, _ := os.ReadFile(filepath.Join(root, marshalInboxFile))
		t.Fatalf("the changed draft was rejected: %s\n%s", w.marshalPanel().Note, inbox)
	}
	m.mu.Lock()
	now, pending := m.runID, m.pending
	m.mu.Unlock()
	latest, stored, err := w.store.LatestMarshalRun(ctx, w.projectID)
	if err != nil || now != runID || latest != runID {
		t.Fatalf("the change left its run: session %s, stored %s, %v", now, latest, err)
	}
	got := stored.Value
	if got.State != marshal.Drafting || !got.AmendmentPendingResume || got.Pause == nil || got.Pause.Code != "owner_change" || got.Tasks[0].State != marshal.Merged {
		t.Fatalf("the run does not wait with its merged work: %+v", got)
	}
	changed, err := w.store.GetPlan(ctx, got.PlanID, got.PlanVersion)
	if err != nil || changed.Goal.GoalID != goal.ID || changed.Goal.Revision != goal.Revision+1 {
		t.Fatalf("the changed plan is not bound to the changed goal: %+v %v", changed.Goal, err)
	}
	if pending != nil || m.heldCount() != 0 || w.currentChange() != nil {
		t.Fatalf("the applied change is still open: pending=%v held=%d card=%+v", pending != nil, m.heldCount(), w.currentChange())
	}
	if !amendmentAwaitsApproval(w.marshalPanel()) {
		t.Fatalf("no approval card for the changed plan: %+v", w.marshalPanel())
	}
}
