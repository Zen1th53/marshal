package conversation

import (
	"slices"
	"strings"
	"time"
)

const firstWord = "Waiting for the first word"

// tells reports whether an event brings something of the engine's own. That it thinks,
// without a thought, can be told before the engine has begun. It is the engine's word only
// after a line has said that its first word is waited for. It needs mu, before e is taken.
func (r *turn) tells(e Event) bool {
	switch e.Kind {
	case TextPiece:
		return e.Text != ""
	case Thinking:
		b := r.now()
		return e.Text != "" || e.On && b != nil && strings.HasPrefix(b.text, firstWord)
	case ActivityStep, Asked, StepsTold:
		return true
	}
	return false
}

// signs reports whether an event ends the silence of the engine.
func (r *turn) signs(e Event) bool {
	return r.tells(e) || r.heard && (e.Kind == Thinking || e.Kind == Answered)
}

// busy reports whether something goes on that needs no word: a thought or a step.
func (r *turn) busy() bool {
	return r.thinking || slices.ContainsFunc(r.blocks, func(b *block) bool { return b.kind == "tool_use" && b.state == "running" })
}

// does is what really happens in a running reply now, in the words that stand beside its
// clock. It needs mu.
func (r *turn) does() string {
	if b := r.now(); b != nil {
		switch {
		case b.kind == "retry":
			return "Trying again"
		case inLine(b):
			return strings.TrimRight(b.text, " .…")
		}
		return "Getting ready" // the line above the clock says with what
	}
	switch {
	case !r.heard:
		return firstWord
	case r.thinking:
		return "Thinking"
	}
	return "Working"
}

// now is the line about what happens at this moment; nil when there is none.
func (r *turn) now() *block {
	if n := len(r.blocks); r.goes() && n > 0 && (r.blocks[n-1].kind == "progress" || r.blocks[n-1].kind == "retry") {
		return r.blocks[n-1]
	}
	return nil
}

// inLine reports whether a line says in a few words what goes on, as "Starting Codex…" does.
// It stands beside the clock then, and nowhere else.
func inLine(b *block) bool {
	if b.kind != "progress" || len(b.text) > 60 || waitsForLimit(b.text) {
		return false
	}
	first, _, _ := strings.Cut(b.text, " ")
	return slices.Contains([]string{"Sending", "Starting", "Waiting", "Stopping"}, first)
}

func waitsForLimit(line string) bool { return strings.HasPrefix(line, "Waiting for the limit") }

// silent returns the start of the current wait for a word of the engine: its first one, or the
// next one in the middle of a reply.
func (r *turn) silent() time.Time {
	switch {
	case !r.goes() || r.stopping || r.heard && r.busy():
		return time.Time{}
	case !r.silentSince.IsZero():
		return r.silentSince
	case r.heard:
		return latest(r.sign, r.handed)
	}
	return latest(r.started, r.handed)
}

// retryAt allows a repeat only while every model asked is still silent.
func (r *turn) retryAt() time.Time {
	if r.original == nil {
		return time.Time{}
	}
	since := r.silent()
	if rests := r.resting(); rests == r {
		if slices.ContainsFunc(r.blocks, func(b *block) bool { return b.kind == "tool_use" }) {
			return time.Time{} // what the lead has done already would be done twice
		}
		since = r.second.silent()
	} else if r.second != nil && rests == nil {
		other := r.second.silent()
		if other.IsZero() || !r.absent && since.IsZero() {
			return time.Time{}
		}
		if other.After(since) {
			since = other
		}
	}
	if since.IsZero() {
		return since
	}
	return since.Add(20 * time.Second)
}

func (c *Chat) resend(t *talk, id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := t.running()
	if r == nil || r.id != id || t.asked != nil {
		return "The reply has changed."
	}
	if at := r.retryAt(); at.IsZero() || time.Now().Before(at) {
		return "This reply cannot be sent again now."
	}
	r.resend, r.stopping = true, true
	if r.second != nil {
		r.second.stopping = true
	}
	r.cancel()
	c.changed()
	return ""
}
