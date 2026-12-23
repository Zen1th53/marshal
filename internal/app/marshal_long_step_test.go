package app

import (
	"context"
	"testing"
	"time"
)

// A step of "review X, then merge it" does not wait for the review of another
// task; every other saved order still does.
func TestOrderedStepDoesNotWaitForOtherReviews(t *testing.T) {
	w := &runWriter{}
	defer w.beginReview("other", func(error) {})()
	saved := WithDeferredOwnerApply(t.Context())
	ctx, cancel := context.WithTimeout(WithOwnerSequenceTask(saved, OwnerSequenceTask{}), 5*time.Second)
	defer cancel()
	if err := lockManualOwnerOrder(ctx, w); err != nil {
		t.Fatalf("the ordered step: %v", err)
	}
	w.mu.Unlock()
	short, stop := context.WithTimeout(saved, 100*time.Millisecond)
	defer stop()
	if err := lockManualOwnerOrder(short, w); err == nil {
		t.Fatal("another saved order did not wait")
	}
}
