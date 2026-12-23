//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// The turns of a copied conversation keep the times at which they were said.
// The last of them shows how long it took then, not the moment of the copy.
func TestTurnTimeOfACopiedConversation(t *testing.T) {
	said := time.Now().Add(-26 * time.Hour).Truncate(time.Second)
	w, h, _ := timedConversation(t, "copied-turn",
		control.JournalRecord{Turn: "m1", State: "running", Text: "one", At: said, Carried: true},
		control.JournalRecord{Turn: "m1", Kind: "text", Message: "a", Text: "the answer", At: said.Add(4 * time.Second), Carried: true},
		control.JournalRecord{Turn: "m1", Kind: "result", At: said.Add(9 * time.Second), Carried: true})
	now := time.Now()
	chatWaitFor(t, "the time of the copied turn", func() bool { return shownTurnTime(w, now) == "9s" })

	h.add(control.JournalRecord{Turn: "m2", State: "running", Text: "two", At: now})
	chatWaitFor(t, "the time of the owner's next message", func() bool { return shownTurnTime(w, now.Add(3*time.Second)) == "3s" })
}
