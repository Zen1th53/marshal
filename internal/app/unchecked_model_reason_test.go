package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// A chosen model that was never checked is answered with the command that
// checks it, first and without a colon. Other causes keep their own words.
func TestUncheckedModelIsAnsweredWithItsCheck(t *testing.T) {
	check := modelCheckCommand("claude", "synthetic-model")
	unchecked := fmt.Errorf("start: %w", &roleModelError{role: "planner", detail: "claude synthetic-model was not confirmed by the provider", check: check})
	got := UncheckedModelReason(unchecked)
	if got != "Run /harness verify claude synthetic-model, then try again. This model is not checked yet." || strings.Contains(got, ":") {
		t.Fatalf("%q", got)
	}
	if NoStrongModelReason(unchecked) != got || !errors.Is(unchecked, model.ErrUnavailable) {
		t.Fatalf("the general reason: %q", NoStrongModelReason(unchecked))
	}
	other := &roleModelError{role: "planner", detail: "claude is not signed in"}
	for _, cause := range []error{nil, errors.New("disk full"), other} {
		if got := UncheckedModelReason(cause); got != "" {
			t.Errorf("%v: %q", cause, got)
		}
	}
	if got := NoStrongModelReason(other); !strings.Contains(got, "claude is not signed in") {
		t.Errorf("another cause: %q", got)
	}
}

// The words after a model is chosen come from the same check.
func TestAChosenModelNamesItsMissingCheck(t *testing.T) {
	r := runtimeForPlan(t)
	if got := r.RoleModelCheck(t.Context(), "planner", "claude", "synthetic-model"); got != "/harness verify claude synthetic-model" {
		t.Errorf("a model that was never checked: %q", got)
	}
	if got := r.RoleModelCheck(t.Context(), "planner", "claude", ""); got != "" {
		t.Errorf("the provider's own choice: %q", got)
	}
}
