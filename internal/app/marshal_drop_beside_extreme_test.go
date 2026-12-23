//go:build !governed

package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// In an Auto run the owner drops one task while another moves. The order was
// given for an older state of the run; it stands, because its own task is as the
// owner saw it. The other task and the run go on.
func TestDropInAnAutoRunBesideAMovingTask(t *testing.T) {
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", manualOrderFor("order-2"))
	if err != nil || second.RunID != first.RunID {
		t.Fatalf("second order: %+v, %v", second, err)
	}
	change := func(edit func(*marshal.Run)) int64 {
		t.Helper()
		run, rev, err := service.load(ctx, first.RunID)
		if err != nil {
			t.Fatal(err)
		}
		edit(&run)
		if err := service.save(ctx, first.RunID, run, rev); err != nil {
			t.Fatal(err)
		}
		return rev + 1
	}
	seenAt := change(func(run *marshal.Run) { run.Settings.WorkMode, run.State = marshal.WorkModeAuto, marshal.Dispatching })
	run, err := service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	seen := TaskCommandDigest(run.Tasks[taskIndex(run, second.TaskID)])
	moving := taskIndex(run, first.TaskID)
	change(func(run *marshal.Run) { run.Tasks[moving].State = marshal.Dispatched })

	if _, err := r.ManualRunStage(ctx, service, first.RunID, seenAt, "drop", second.TaskID); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("an order that does not say what the owner saw: %v", err)
	}
	reply, err := r.ManualRunStage(WithManualTaskTarget(ctx, seen), service, first.RunID, seenAt, "drop", second.TaskID)
	if err != nil || !strings.HasPrefix(reply, second.TaskID+" is dropped") {
		t.Fatalf("drop: %q, %v", reply, err)
	}
	if run, err = service.Snapshot(ctx, first.RunID); err != nil {
		t.Fatal(err)
	}
	if !marshal.TaskDropped(run, run.Tasks[taskIndex(run, second.TaskID)]) {
		t.Errorf("the task is %s", run.Tasks[taskIndex(run, second.TaskID)].State)
	}
	if run.Tasks[moving].State != marshal.Dispatched || run.State != marshal.Dispatching || run.Pause != nil {
		t.Errorf("the other task is %s, the run %s, pause %+v", run.Tasks[moving].State, run.State, run.Pause)
	}

	// A task that changed since is not dropped by the old order.
	change(func(run *marshal.Run) { run.Tasks[moving].State = marshal.HandedIn })
	stale := TaskCommandDigest(marshal.Task{PlanTaskID: first.TaskID, State: marshal.Queued})
	var changed *manualTaskChangedError
	if _, err := r.ManualRunStage(WithManualTaskTarget(ctx, stale), service, first.RunID, seenAt, "drop", first.TaskID); !errors.As(err, &changed) {
		t.Errorf("an order for a task that changed: %v", err)
	}
}

// A review that advises changes says it too when both reviews ran on one engine
// and model, after what the reviewer asks for.
func TestAdviceSaysThatBothReviewsRanOnOneModel(t *testing.T) {
	note := sameReviewModelNote(marshal.Review{Reviewer: "marshal:codex", Model: "gpt-6.3-astra"}, marshal.Review{Reviewer: "cross-review:codex", Model: "gpt-6.3-astra"})
	if note == "" {
		t.Fatal("no sentence for two reviews on one model")
	}
	for _, notes := range [][]string{{note}, {"another note"}, nil} {
		s := safetyTestService(t, marshal.Run{State: marshal.Reviewing, Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.HandedIn}}})
		run, rev, err := s.load(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		review := marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal:codex", Reasons: []string{"the title is missing"},
			Independent: &marshal.IndependentReview{Verdict: marshal.VerdictAccept, Reviewer: "cross-review:codex", Notes: notes}}
		data := map[string]any{}
		setReviewReturn(data, "T01", 1, "marshal:codex", review.Reasons, true)
		if err := s.saveManualReviewReturn(t.Context(), "run", run, rev, "T01", 1, review, data); err != nil {
			t.Fatal(err)
		}
		history, err := s.Store.MarshalDecisions(t.Context(), "run")
		if err != nil || len(history) == 0 {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(AcceptedReviewNotes(history[len(history)-1]), " "), note) != (len(notes) > 0 && notes[0] == note) {
			t.Errorf("Activity notes %v", history)
		}
		row, err := s.Store.GetMarshalReview(t.Context(), "run", "T01", 1)
		if err != nil {
			t.Fatal(err)
		}
		reasons := s.manualReviewReplyReasons(t.Context(), "run", "T01", 1, row.Value)
		want := []string{"marshal:codex: the title is missing"}
		if len(notes) > 0 && notes[0] == note {
			want = append(want, "Review note · "+note)
		}
		if strings.Join(reasons, "\n") != strings.Join(want, "\n") {
			t.Errorf("with the notes %q the reply says %q", notes, reasons)
		}
	}
}

// Two finished builds wait to be read when the owner drops one of them. The drop
// is refused while its result waits, and neither result is lost.
func TestDropWhileFinishedBuildsWaitLosesNoResult(t *testing.T) {
	var refused error
	m, first, second, one, two := twoBuildsAtOnce(t, func(m manualParallelRun, first, _ string) {
		run, rev, err := m.service.load(m.ctx, m.runID)
		if err != nil {
			t.Fatal(err)
		}
		_, refused = m.service.dropOwnerTask(m.ctx, m.runID, run, rev, first, "owner", false)
	})
	if refused == nil || refused.Error() != manualTaskBuilding(first, "drop it").Error() {
		t.Errorf("the drop of a build that is being read: %v", refused)
	}
	expectTwoBuildsKept(t, m, first, one)
	expectTwoBuildsKept(t, m, second, two)
}
