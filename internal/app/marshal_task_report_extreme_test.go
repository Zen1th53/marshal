//go:build !governed

package app

import (
	"strings"
	"testing"
)

func TestMarshalTaskReportWorkerAndReview(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	report := func() MarshalTaskReport {
		t.Helper()
		run, err := service.Snapshot(ctx, result.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return r.MarshalTaskReport(ctx, result.RunID, run, run.Tasks[0])
	}
	if got := report(); got.HandInAttempt != 0 || !strings.Contains(got.Report, "No hand-in is recorded") {
		t.Fatalf("before build: %+v", got)
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	got := report()
	if got.HandInAttempt == 0 || got.Review != nil || !strings.Contains(got.Report, "No review is recorded") {
		t.Fatalf("after build: %+v", got)
	}
	built := got.Attempt
	token := "ghp_" + strings.Repeat("a", 36)
	manualReviewStubVerdict(t, calls, "return", "advice A "+token)
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID); err != nil {
		t.Fatal(err)
	}
	got = report()
	if got.Review == nil || !got.Review.Current || !got.Review.AdviceOnly || strings.Contains(strings.Join(got.Review.Reasons, " "), token) || !strings.Contains(got.Report, "advice A") {
		t.Fatalf("after review: %+v %+v", got, got.Review)
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	got = report()
	if got.Attempt != built+1 || got.Review == nil || got.Review.Attempt != built || got.Review.Current ||
		!strings.Contains(got.Report, "earlier build") || strings.Contains(got.Report, "owner ordered another build") {
		t.Fatalf("after rebuild: %+v %+v", got, got.Review)
	}
}
