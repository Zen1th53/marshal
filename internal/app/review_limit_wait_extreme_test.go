//go:build !governed

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A review that no provider can take because of a limit waits for the reset, as
// a build does; every other refusal of a reviewer is the owner's.
func TestReviewAtItsLimitWaitsForTheReset(t *testing.T) {
	for _, limited := range []bool{true, false} {
		s, _ := marshalFixture(t, 1)
		startIntegrityRun(t, s, marshal.Budget{})
		for _, state := range []marshal.TaskState{marshal.Dispatched, marshal.HandedIn} {
			run, rev, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			run.Tasks[0].State = state
			if err := s.save(t.Context(), "run", run, rev); err != nil {
				t.Fatal(err)
			}
		}
		reset := s.clock().Add(time.Hour)
		cause := &roleModelError{role: "primary reviewer", detail: "claude is out", taskID: "a", limited: limited, until: reset}
		if err := s.pauseStageFailure(t.Context(), "run", "review", cause); err == nil {
			t.Fatal("the review went on")
		}
		paused := mustSnapshot(t, s, "run")
		if paused.Pause == nil || LimitPauseRecoverable(paused, 1) != limited {
			t.Fatalf("limited %v: %+v", limited, paused.Pause)
		}
		if limited && !paused.Pause.Until.Equal(reset) || !limited && !strings.HasPrefix(paused.Pause.Reason, NoStrongModel) {
			t.Fatalf("limited %v: %+v", limited, paused.Pause)
		}
		if resumed, _, err := s.RecoverLimitPause(t.Context(), "run"); err != nil || resumed {
			t.Fatalf("resumed without a provider that shows limit left: %v %v", resumed, err)
		}
	}
}

// Claude ends a review at its limit with these words.
func TestReviewerLimitInClaudesWordsIsALimit(t *testing.T) {
	text := `Marshal model turn: exit status 1: {"type":"result","is_error":true,"result":"You've hit your limit \u00b7 resets in 2 minutes"}`
	if reason := providerLimitReason([]byte(text)); !strings.Contains(reason, "hit your limit") {
		t.Fatalf("read as %q", reason)
	}
	if wait, known := parseCooldownFound(providerLimitText(text), time.Now()); !known || wait != 2*time.Minute {
		t.Fatalf("wait %v %v", wait, known)
	}
}
