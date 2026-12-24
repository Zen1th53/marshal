package memory

import (
	"time"

	"github.com/Zen1th53/marshal/internal/memory/remember"
)

// What says what happened to a memory.
type What string

const (
	Proposed    What = remember.Proposed
	Kept        What = remember.Kept
	Changed     What = remember.Changed     // the user edited it
	Replaced    What = remember.Replaced    // the user kept a proposal in its place
	BroughtBack What = remember.BroughtBack // the user took an earlier text again
	TakenOver   What = remember.TakenOver   // it comes from an older Marshal
	FromFile    What = remember.FromFile    // it comes from a file; see TakeFromFile
)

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
	if h.book == nil {
		return errNotConnected
	}
	return h.book.BringBack(id, at)
}

// Gone is what stays of a memory that the user dropped or forgot. Its text is gone.
type Gone struct {
	Title string
	Kind  Kind
	By    Proposer
	Kept  bool   // false: it was a proposal that the user dropped
	Why   string // the reason given to Forget; may be empty
	At    time.Time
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
		gone = append(gone, Gone{g.Title, Kind(g.Kind), Proposer(g.By), g.Kept, g.Why, g.At})
	}
	return gone, err
}
