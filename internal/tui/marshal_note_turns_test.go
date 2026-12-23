//go:build linux

package tui

import (
	"slices"
	"testing"
)

// Notes that wait together are one turn, without those whose matter is over; an
// owner's message is a turn of its own.
func TestNotesThatWaitTogetherAreOneTurn(t *testing.T) {
	tr := newFakeChatTransport()
	w, _ := durableChat(t, tr)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	note := func(text string, settled func() bool) { w.noticeUnless(t.Context(), marshalNotePrefix+text, settled) }
	refused := w.untilNextDraft()
	note("The runtime refused your plan draft.", refused)
	note("The run paused.", nil)
	note("Continue planning.", refused)
	note("The run closed.", func() bool { return false })
	w.sayToMarshal(t.Context(), "Thank you.")
	w.drafts.taken.Add(1) // the corrected draft
	endTurn(w, tr)
	want := []string{"earlier", "[Marshal] The run paused.\n\n[Marshal] The run closed."}
	chatWaitFor(t, "the notes", func() bool { return len(tr.sentTurns()) == 2 })
	if w.marshalTurnFromOwner() {
		t.Error("the notes are the owner's turn")
	}
	endTurn(w, tr)
	want = append(want, "Thank you.")
	chatWaitFor(t, "the owner's message", func() bool { return len(tr.sentTurns()) == 3 })
	if got := tr.sentTurns(); !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}
