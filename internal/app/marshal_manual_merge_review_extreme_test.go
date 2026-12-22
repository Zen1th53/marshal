//go:build !governed

package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// heldManualReviewer keeps its first review open until the test releases it.
type heldManualReviewer struct {
	MarshalModel
	turns   *atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (m heldManualReviewer) Review(ctx context.Context, _ marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, error) {
	if m.turns.Add(1) == 1 {
		close(m.entered)
		select {
		case <-m.release:
		case <-ctx.Done():
			return marshal.Review{}, ctx.Err()
		}
	}
	return marshal.Review{Verdict: marshal.VerdictAccept, ArchitectureVerdict: "not applicable", Reasons: []string{"the order criterion holds"}, EvidenceRefs: []string{"result:" + h.ResultCommit}}, nil
}

// A task is merged while another task of the same run is under review: the
// merge lands at once, and the review's verdict is about the work as it is
// after that merge, never about the older head it started on.
func TestManualMergeWhileAnotherIsReviewed(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	for _, id := range []string{first, second} {
		if reply, err := m.stage("build", id); err != nil {
			t.Fatalf("build of %s = %q, %v", id, reply, err)
		}
	}
	held := heldManualReviewer{MarshalModel: m.service.Model, turns: new(atomic.Int32), entered: make(chan struct{}), release: make(chan struct{})}
	m.service.Model = held
	m.service.Reviewer = "marshal"
	m.service.CrossReview = func(_ context.Context, _ marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{Verdict: marshal.VerdictAccept, ArchitectureVerdict: "not applicable", Reviewer: "independent", SessionID: "independent-session", FreshSession: true, EvidenceRefs: []string{"result:" + h.ResultCommit}}, "claude", nil
	}
	reviewed := m.start("review", second)
	select {
	case <-held.entered:
	case got := <-reviewed:
		t.Fatalf("review of %s ended early: %q", second, got)
	case <-time.After(manualParallelStep):
		t.Fatalf("review of %s did not start", second)
	}

	if got := manualAnswer(t, "merge of "+first+" while "+second+" is reviewed", m.start("merge", first)); !strings.HasSuffix(got, "|<nil>") || !strings.Contains(got, first+" is merged") {
		t.Fatalf("merge of %s while %s is reviewed = %q", first, second, got)
	}
	if state := m.task(first).State; state != marshal.Merged {
		t.Fatalf("%s after its merge = %s", first, state)
	}
	if step := m.service.RunLongStep(m.runID); step != "review" {
		t.Fatalf("after the merge the run reports %q; want the review of %s", step, second)
	}
	// The task under review still waits for its own review.
	if got := manualAnswer(t, "merge of "+second, m.start("merge", second)); !strings.Contains(got, "waits for the review of "+second) {
		t.Fatalf("merge of %s during its own review = %q", second, got)
	}
	run, err := m.service.Snapshot(m.ctx, m.runID)
	if err != nil {
		t.Fatal(err)
	}
	head, exists, err := m.service.observeIntegrationHead(m.ctx, m.runID, run)
	if err != nil || !exists {
		t.Fatalf("integration head after the merge = %q, %v, %v", head, exists, err)
	}

	close(held.release)
	if got := manualAnswer(t, "review of "+second, reviewed); !strings.HasSuffix(got, "|<nil>") || !strings.Contains(got, "Review passed") {
		t.Fatalf("review of %s after the merge of %s = %q", second, first, got)
	}
	review, err := m.r.Store().GetMarshalReview(m.ctx, m.runID, second, 1)
	if err != nil || review.Value.Verdict != marshal.VerdictAccept || review.Value.IntegrationHead != head {
		t.Fatalf("stored review = %+v, %v; want a verdict on %s", review.Value, err, head)
	}
	if got := held.turns.Load(); got != 2 {
		t.Fatalf("review turns = %d; want one on the old head and one on the new", got)
	}
	if got := manualAnswer(t, "merge of "+second, m.start("merge", second)); !manualDelivered(got) {
		t.Fatalf("merge of %s = %q", second, got)
	}
}
