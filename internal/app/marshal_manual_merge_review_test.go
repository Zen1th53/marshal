package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Another task's review never decides a merge: the merge is judged by its own
// task, in both editions.
func TestManualMergeIsDecidedByItsOwnTask(t *testing.T) {
	ctx, r, service := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-merge", IdempotencyKey: "merge"}
	order, err := r.ManualOrder(ctx, service, envelope, "", "RUN-merge", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	merge := func() error {
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.ManualRunStage(ctx, service, order.RunID, row.Revision, "merge", order.TaskID)
		return err
	}
	alone := merge()
	if alone == nil {
		t.Fatal("an unbuilt task was merged")
	}
	writer := service.runWriter(order.RunID)
	finish := writer.beginReview("another-task", func(error) {})
	beside := merge()
	finish()
	if beside == nil || beside.Error() != alone.Error() || errors.Is(beside, ErrManualRunBusy) {
		t.Fatalf("merge beside another review = %v; want its own answer %v", beside, alone)
	}
	// Its own review does hold it.
	finish = writer.beginReview(order.TaskID, func(error) {})
	defer finish()
	var wait *ManualReviewWait
	if err := merge(); !errors.As(err, &wait) || wait.Task != order.TaskID {
		t.Fatalf("merge during its own review = %v", err)
	}
}

// headMovingReviewer merges another task during its first review turn.
type headMovingReviewer struct {
	MarshalModel
	turns *int
	merge func()
}

func (m headMovingReviewer) Review(ctx context.Context, task marshal.Task, h marshal.HandIn, control marshal.Control) (marshal.Review, error) {
	if *m.turns++; *m.turns == 1 {
		m.merge()
	}
	return m.MarshalModel.Review(ctx, task, h, control)
}

// A review during which another task was merged is repeated on the merged
// work, in both editions.
func TestReviewIsRepeatedAfterAMergeDuringIt(t *testing.T) {
	s, repo := integrationOrderFixture(t, 2, filepath.Join(t.TempDir(), "state.db"), nil, false)
	acceptTask(t, s, "a")
	handInTask(t, s, "b")
	writer, turns := s.runWriter("run"), 0
	s.Model = headMovingReviewer{MarshalModel: s.Model, turns: &turns, merge: func() {
		writer.mu.Lock()
		defer writer.mu.Unlock()
		if err := s.Merge(t.Context(), "run", "a"); err != nil {
			t.Errorf("merge during the review: %v", err)
		}
		if step := writer.longStepNow(); step != "review" {
			t.Errorf("after the merge the run reports %q; want the review", step)
		}
	}}
	writer.mu.Lock()
	verdict, err := s.Review(context.WithValue(t.Context(), reviewWriterContextKey{}, writer), "run", "b", knownCharge())
	writer.mu.Unlock()
	if err != nil || verdict != marshal.VerdictAccept || turns != 2 {
		t.Fatalf("review = %s, %v after %d turns; want an accept after 2", verdict, err, turns)
	}
	head := marshalGit(t, repo, "rev-parse", integrationRef())
	review, err := s.Store.GetMarshalReview(t.Context(), "run", "b", 1)
	if err != nil || review.Value.IntegrationHead != head {
		t.Fatalf("stored review = %+v, %v; want a verdict on %s", review.Value, err, head)
	}
}
