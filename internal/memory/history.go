package memory

import (
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/remember"
)

// What says what happened to a memory: "proposed", "kept", "changed" by the user,
// "replaced" by a proposal that the user kept, "brought back" to an earlier text,
// "taken over" from an older Marshal, or "from a file".
type What string

// Step is one thing that happened to a memory.
type Step struct {
	What         What
	At           time.Time
	By           Proposer // whose text it is since then; empty when the text stayed
	Conversation string   // where that text was proposed; may be empty
	Before       *Text    // what the memory said until then; nil when the text stayed
}

// History returns what happened to a memory, the oldest first. Of very many steps
// the first and the last ones are kept.
func (h *Head) History(id string) ([]Step, error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	found, err := h.book.History(id)
	var steps []Step
	for _, s := range found {
		step := Step{What: What(s.What), At: s.At, By: Proposer(s.By), Conversation: s.Conversation}
		if s.Title != "" {
			step.Before = &Text{s.Title, s.Body, Kind(s.Kind)}
		}
		steps = append(steps, step)
	}
	return steps, err
}

// BringBack gives a memory the text of Step.Before again; at is the At of that
// step. The text it has now goes into the history.
func (h *Head) BringBack(id string, at time.Time) error {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	return h.book.BringBack(id, at)
}

// Gone is what stays of a memory that the user dropped or forgot. Its text is gone.
type Gone struct {
	Title     string // empty when it was forgotten: no word of it stays
	Kind      Kind
	By        Proposer
	Kept      bool   // whether the note was kept before removal
	Forgotten bool   // false for Drop
	Why       string // the reason given to Forget; may be empty
	At        time.Time
}

// Gone returns the last memories that went, the last one first. Those that could
// be read are returned also with an error.
func (h *Head) Gone() ([]Gone, error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	found, err := h.book.Gone()
	var gone []Gone
	for _, g := range found {
		if g.Forgotten && g.Title != "" {
			g.Title = ""
			if err == nil {
				err = errTitlesLeft
			}
		}
		gone = append(gone, Gone{g.Title, Kind(g.Kind), Proposer(g.By), g.Kept, g.Forgotten, g.Why, g.At})
	}
	return gone, err
}

var errTitlesLeft = errors.New("the names of some forgotten memories are still in Marshal's files, because the list could not be saved; the next start of Marshal tries again")

// dropEarlierTitles takes the titles out that earlier versions kept of forgotten memories.
// When it cannot, Gone says so and the next Connect tries again. The lock is taken only
// when there is something to do.
func (h *Head) dropEarlierTitles() {
	if !h.book.Titled() {
		return
	}
	release, err := h.beginChange()
	if err != nil {
		return
	}
	defer release()
	_ = h.book.DropTitles()
}

// TellsForgottenTitle reports whether the bytes of a record of the kind "memory-gone" still
// have the title of a forgotten memory, as versions up to 1.1.2 wrote it. It is for the saved
// copies, which keep such records. It is false for a dropped memory, whose title stays, and
// for what cannot be read.
func TellsForgottenTitle(record []byte) bool { return remember.TellsTitle(record) }
