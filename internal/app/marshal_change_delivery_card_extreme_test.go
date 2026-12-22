//go:build !governed

package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The change arrives while the Deliver card is on the Board. The card goes,
// its late answer delivers nothing, and the change is on the same run.
func TestChangedPlanWithdrawsTheDeliveryCard(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s := changeFixture(t)
	r, local := deliveryOwner(t, s)
	s.runtime = r
	before := marshalGit(t, s.Repository, "rev-parse", "main")
	ready, done := make(chan struct{}, 1), make(chan struct{})
	var ended marshal.Run
	var execErr error
	go func() {
		defer close(done)
		ended, execErr = s.Execute(ctx, "run", MarshalTaskBrief, func(marshal.Run) {
			if len(r.PendingOwnerDeliveries()) == 1 {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-ready:
	case <-done:
		t.Fatalf("the run ended before its Deliver card: %s %v", ended.State, execErr)
	}
	cards := r.PendingOwnerDeliveries()
	d := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	var run marshal.Run
	var err error
	// The card is announced a moment before the execution waits on it.
	for {
		if run, err = s.StartPlanningFromDraft(ctx, "run", "write", d, marshal.Budget{}); err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		cancel()
		<-done
		t.Fatalf("the change was refused at the Deliver card: %v", err)
	}
	<-done
	if execErr != nil || ended.State != marshal.Drafting || !run.AmendmentPendingResume {
		t.Fatalf("the execution did not hand over to the changed plan: %s %v", ended.State, execErr)
	}
	if len(r.PendingOwnerDeliveries()) != 0 {
		t.Fatal("the Deliver card stayed after the change")
	}
	if err := r.ConfirmOwnerDelivery(local, cards[0], "late answer"); err == nil {
		t.Fatal("a late Deliver was accepted")
	}
	if got := marshalGit(t, s.Repository, "rev-parse", "main"); got != before {
		t.Fatalf("the target moved to %s", got)
	}
}
