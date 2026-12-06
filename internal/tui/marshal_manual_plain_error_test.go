package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A review that waits for the architecture offers accepting the task
// without review only in the edition that allows it: the governed edition
// refuses that step, so its text must not point to it.
func TestManualPlainErrorOffersUnreviewedAcceptOnlyWhereAllowed(t *testing.T) {
	err := manualPlainError(fmt.Errorf("review: %w", projectcontext.ErrReviewPending))
	if err == nil || !strings.Contains(err.Error(), "Accept it on the Web Board (w)") {
		t.Fatalf("plain error = %v", err)
	}
	if got := strings.Contains(err.Error(), "without review"); got != marshal.ManualSafeguardsOptional {
		t.Fatalf("offers accepting without review = %v, want %v: %q", got, marshal.ManualSafeguardsOptional, err.Error())
	}
}
