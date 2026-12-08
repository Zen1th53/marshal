//go:build !governed

package app

import (
	"strings"
	"testing"
)

// A hand-in nobody reviewed is reported as already built; a review, or any
// other task state, lifts that.
func TestManualBuiltUnreviewed(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if text, ok := service.ManualBuiltUnreviewed(ctx, result.RunID, result.TaskID); ok {
		t.Fatalf("a queued task is reported built: %q", text)
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	text, ok := service.ManualBuiltUnreviewed(ctx, result.RunID, result.TaskID)
	if !ok {
		t.Fatal("an unreviewed hand-in is not reported built")
	}
	for _, want := range []string{"already built", "no new build was started", "merge", "build " + result.TaskID + " again"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q: %s", want, text)
		}
	}
	if _, ok := service.ManualBuiltUnreviewed(ctx, result.RunID, "no-such-task"); ok {
		t.Fatal("an unknown task is reported built")
	}
	manualReviewStubVerdict(t, calls, "return", "advice")
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID); err != nil {
		t.Fatal(err)
	}
	if text, ok := service.ManualBuiltUnreviewed(ctx, result.RunID, result.TaskID); ok {
		t.Fatalf("a reviewed hand-in is reported unreviewed: %q", text)
	}
}
