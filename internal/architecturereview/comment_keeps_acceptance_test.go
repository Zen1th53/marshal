package architecturereview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Issue #559: after Accept, a comment on the same page was answered and the
// page went back to "Accept architecture", state.json said approved false and
// the Board asked for the Accept again. The Accept had persisted; queueing the
// comment cleared it. A comment never changes the architecture, so it must
// never undo or lose the acceptance, answered, still open, or reloaded.
func TestCommentKeepsAcceptance(t *testing.T) {
	for _, status := range []string{"answered", "needs_clarification"} {
		t.Run(status, func(t *testing.T) {
			r := newFixture(t, func(ctx context.Context, e json.RawMessage) (json.RawMessage, error) {
				return resultFixture(e, status, false), nil
			})
			if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
				t.Fatal(err)
			}
			accepted := stateFixture(t, r)
			if accepted["approved"] != true {
				t.Fatal("Accept was not persisted")
			}
			if err := applyFixture(t, r, requestFixture(t, r, "submit")); err != nil {
				t.Fatal(err)
			}
			if s := stateFixture(t, r); s["approved"] != true {
				t.Fatal("queueing a comment cleared the acceptance")
			}
			if control := r.RequestControl(); control.Reopens {
				t.Fatal("a comment is reported as reopening the accepted architecture")
			}
			after := waitFixture(t, r, status)
			if after["approved"] != true || after["revision"] != accepted["revision"] || after["digest"] != accepted["digest"] || !equalJSON(after["approval"], accepted["approval"]) {
				t.Fatalf("the answered comment changed the acceptance: %s", mustState(r))
			}
			// The stored state, read again as on a restart, is still accepted.
			reopened, err := New(r.config)
			if err != nil {
				t.Fatalf("an accepted state with a comment does not load: %v", err)
			}
			if s := stateFixture(t, reopened); s["approved"] != true {
				t.Fatal("the reloaded review lost the acceptance")
			}
		})
	}
}

// A change request still reopens the accepted architecture: the confirmation
// says so and the new revision needs the owner's Accept.
func TestChangeRequestStillReopensAcceptance(t *testing.T) {
	r := newFixture(t, func(ctx context.Context, e json.RawMessage) (json.RawMessage, error) {
		return resultFixture(e, "answered", false), nil
	})
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
		t.Fatal(err)
	}
	q := requestFixture(t, r, "submit")
	q["request_type"] = "change"
	if err := applyFixture(t, r, q); err != nil {
		t.Fatal(err)
	}
	if s := stateFixture(t, r); s["approved"] != false {
		t.Fatal("a change request on an accepted page did not reopen it")
	}
	// The answer is written in the background: let it land before the
	// temporary state folder is removed.
	waitFixture(t, r, "answered")
}

// The text limit is named with the amount, never "empty or too long".
func TestRequestTextLimitSaysByHowMuch(t *testing.T) {
	r := newFixture(t, func(ctx context.Context, e json.RawMessage) (json.RawMessage, error) {
		return resultFixture(e, "answered", false), nil
	})
	q := requestFixture(t, r, "submit")
	q["comment"] = strings.Repeat("x", MaxRequestCharacters+13)
	err := applyFixture(t, r, q)
	if err == nil || !strings.Contains(err.Error(), "5013 characters") || !strings.Contains(err.Error(), "limit is 5000") || !strings.Contains(err.Error(), "by 13 characters") {
		t.Fatalf("over-limit error = %v", err)
	}
	// Characters are code points, as the page counts them.
	q["comment"] = strings.Repeat("😀", MaxRequestCharacters)
	if err := applyFixture(t, r, q); err != nil {
		t.Fatalf("5000 characters refused: %v", err)
	}
	waitFixture(t, r, "answered")
	if !strings.Contains(reviewHTML, fmt.Sprintf("const REQUEST_MAX=%d;", MaxRequestCharacters)) {
		t.Fatal("the page's limit differs from MaxRequestCharacters")
	}
}
