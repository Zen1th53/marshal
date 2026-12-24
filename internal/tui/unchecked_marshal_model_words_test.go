//go:build linux

package tui

import (
	"strings"
	"testing"
)

// A model that was never checked is saved, and the answer begins with the check
// the chat needs before it can start.
func TestSavingAnUncheckedModelNamesItsCheckFirst(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	out, err := w.marshalSettings(t.Context(), []string{"marshal-model", "opus"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "This model is not checked yet: with your next message a card offers the check, one click. ") || !strings.Contains(out, "model opus") {
		t.Fatalf("the answer is %q", out)
	}
	if got := marshalOwnStored(t, st, w).MarshalModel; got != "opus" {
		t.Fatalf("saved %q", got)
	}
	if out, err = w.marshalSettings(t.Context(), []string{"marshal-model", "default"}); err != nil || strings.Contains(out, "not checked") {
		t.Fatalf("the provider's own model: %q, %v", out, err)
	}
}
