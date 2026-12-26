package conversation

import (
	"slices"
	"strings"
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
