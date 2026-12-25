package terminal

import (
	"strings"
	"time"
)

// What the moving line says from Send to the last word. It names only what is known to
// happen: that a message was sent is no proof that an engine thinks.

// pause is how long after its last piece a text still counts as being written.
const pause = 2 * time.Second

// hears notes what an event tells about how far a reply is.
func (t *turn) hears(k *talk, e Event, now time.Time) {
	t.told = true
	switch e.Kind {
	case Progress:
		if k.job == nil && strings.TrimSpace(e.Text) != "" {
			t.silent = true // an engine is made ready, maybe another one, and has said nothing yet
		}
	case Thinking:
		// Of a conversation the thinking without words only says that the message is under
		// way. The events of a job are the engine's own.
		if k.job != nil && e.On || e.Text != "" {
			t.silent = false
		}
	case TextPiece:
		if e.Text != "" {
			t.silent, t.wrote = false, now
		}
	case Activity, Question, ToDo, Helpers, Retry, Quiet:
		t.silent = false
	}
}

// word is what is happening now.
func (t *turn) word(k *talk, now time.Time) string {
	switch {
	case t.silent && k.job != nil:
		if t.followed || t.told {
			return "Working"
		}
		return "Getting ready"
	case t.silent && t.told:
		return "Waiting for the first word"
	case t.silent && t.followed:
		return "Working" // it was begun elsewhere, and what has come of it is on its way here
	case t.silent:
		return "Sending your message"
	case t.thinking:
		return "Thinking"
	case t.writing && now.Sub(t.wrote) < pause:
		return "Writing"
	}
	return "Working"
}
