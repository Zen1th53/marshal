//go:build !governed

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A review that no provider can take because of a limit waits on the limit
// card. Its owner chooses to wait: only then does the run go on by itself.
func TestReviewAtItsLimitAsksToWaitForTheReset(t *testing.T) {
	// A review that follows a build in the same round fails in its stage.
	for _, tc := range []struct {
		stage   string
		limited bool
	}{{"review", true}, {"dispatch", true}, {"review", false}, {"dispatch", false}} {
		stage, limited := tc.stage, tc.limited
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
		if err := s.pauseStageFailure(t.Context(), "run", stage, cause); err == nil {
			t.Fatal("the review went on")
		}
		paused := mustSnapshot(t, s, "run")
		if paused.Pause == nil || LimitPauseRecoverable(paused, 1) {
			t.Fatalf("%s, limited %v: the runtime took the pause from its owner: %+v", stage, limited, paused.Pause)
		}
		if card := paused.Pause.Code == marshal.CodeProviderLimit && paused.Pause.Until.Equal(reset); card != limited || continuesByItself(paused) != limited {
			t.Fatalf("%s, limited %v: %+v", stage, limited, paused.Pause)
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
