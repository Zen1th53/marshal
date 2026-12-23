package control

import (
	"time"
	"unicode/utf8"
)

// NoteOrder puts an order of the owner that Marshal has carried out itself into
// the conversation, together with Marshal's answer. It carries out nothing, and
// the agent of the conversation is told nothing.
type NoteOrder struct {
	Said   time.Time // when the owner gave it
	Text   string    // the owner's own words
	Answer string
	Failed bool `json:",omitempty"`
}

func (NoteOrder) sessionOperation() {}
func (NoteOrder) Name() string      { return "session/order" }
func (o NoteOrder) Validate() error {
	if o.Said.IsZero() || len(o.Answer) > MaxSessionText || !utf8.ValidString(o.Answer) {
		return invalidOperation("the order has no time, or its answer is too long or not text")
	}
	return validText(o.Text)
}
