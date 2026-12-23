package vm

import (
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// An answer that the owner stopped says so and gives no advice; one that a
// change of the work mode cut off says how to go on.
func TestStoppedAnswerSaysWhoStoppedIt(t *testing.T) {
	for _, tc := range []struct {
		by     string
		advice bool
	}{{CutByOwner, false}, {"manual", true}, {"auto", true}} {
		end := ownerRecord(3, "a", ThreadInterrupted)
		end.CutBy = tc.by
		got := ProjectThread([]ThreadRecord{ownerRecord(1, "a", ThreadRunning), eventRecord(2, ct.Event{Kind: ct.EventText, TurnID: "a", MessageID: "m", Text: "half"}), end})
		if got.Resync || len(got.Turns) != 1 {
			t.Fatalf("%s: %+v", tc.by, got)
		}
		turn := got.Turns[0]
		if turn.Cut == "" || strings.Contains(turn.Cut, "Stopped by you") == tc.advice || (turn.CutAdvice() != "") != tc.advice {
			t.Errorf("%s: %q, advice %q", tc.by, turn.Cut, turn.CutAdvice())
		}
	}
}
