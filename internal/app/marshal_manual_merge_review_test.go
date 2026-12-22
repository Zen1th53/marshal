package app

import (
	"errors"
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
	finish := writer.beginReview("another-task", func() {})
	beside := merge()
	finish()
	if beside == nil || beside.Error() != alone.Error() || errors.Is(beside, ErrManualRunBusy) {
		t.Fatalf("merge beside another review = %v; want its own answer %v", beside, alone)
	}
	// Its own review does hold it.
	finish = writer.beginReview(order.TaskID, func() {})
	defer finish()
	var wait *ManualReviewWait
	if err := merge(); !errors.As(err, &wait) || wait.Task != order.TaskID {
		t.Fatalf("merge during its own review = %v", err)
	}
}
