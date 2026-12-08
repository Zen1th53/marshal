//go:build governed

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The governed edition keeps a non-accepting review as a return: no advisory
// context, a returned task refuses merge, and the reply is not advice.
func TestGovernedReviewIsNotAdvice(t *testing.T) {
	if advisoryReview(context.Background()) != nil {
		t.Fatal("a plain context carries an advisory review")
	}
	run := marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "order-1", State: marshal.Returned}}}
	if err := manualStageReady(run, "merge", "order-1"); err == nil || !strings.Contains(err.Error(), "was returned") {
		t.Fatalf("merge of a returned task: %v", err)
	}
	if got := manualReviewReply("order-1", marshal.VerdictReturn, marshal.HandedIn, []string{"x"}); strings.Contains(got, "advice only") {
		t.Fatalf("governed reply offers advice: %q", got)
	}
}
