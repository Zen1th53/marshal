package past

import (
	"slices"
	"time"
)

// The things that happen to a memory.
const (
	Proposed    = "proposed"
	Kept        = "kept"
	Changed     = "changed"
	Replaced    = "replaced" // a newer proposal took its place
	BroughtBack = "brought back"
	TakenOver   = "taken over" // from an older Marshal
	FromFile    = "from a file"
)

// Step is one thing that happened. Title, Body and Kind are what the memory said
// before it, and empty when the step did not touch the text.
type Step struct {
	What         string    `json:"what"`
	At           time.Time `json:"at"`
	By           string    `json:"by,omitempty"`
	Conversation string    `json:"conversation,omitempty"`
	Title        string    `json:"title,omitempty"`
	Body         string    `json:"body,omitempty"`
	Kind         string    `json:"kind,omitempty"`
}

// most is how many steps a memory keeps.
const most = 20

// Add adds a step. When there are too many the oldest go, but the first one stays:
// it says where the memory comes from.
func Add(steps []Step, s Step) (kept, discarded []Step) {
	steps = append(slices.Clone(steps), s)
	if len(steps) > most {
		discarded = slices.Clone(steps[1 : 1+len(steps)-most])
		steps = slices.Delete(steps, 1, 1+len(discarded))
	}
	return steps, discarded
}

// Gone is what stays of a memory that was dropped or forgotten. Its text does not, and of
// a forgotten one no word.
type Gone struct {
	Excluded map[string]bool `json:"excluded,omitempty"`
	ID       string          `json:"id"`
	Title    string          `json:"title"` // empty for a forgotten one; earlier versions kept it
	Kind     string          `json:"kind"`
	By       string          `json:"by"`
	// Conversation is where it was proposed; empty also when it went before this was noted.
	Conversation string `json:"conversation,omitempty"`

	Forgotten bool      `json:"forgotten,omitempty"`
	Kept      bool      `json:"kept"` // whether it was kept before removal
	Why       string    `json:"why,omitempty"`
	At        time.Time `json:"at"`
}

// mostGone is how many of them a project keeps.
const mostGone = 200

// TooMany returns those that are over the limit, the oldest.
func TooMany(all []Gone) []Gone {
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b Gone) int { return b.At.Compare(a.At) })
	return all[min(len(all), mostGone):]
}
