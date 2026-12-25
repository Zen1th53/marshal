package conversation

import (
	"cmp"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
)

// reading marks the changes that the engine's own permission mode refused, for the one that
// is the Marshal: the user chose a mode in which it only reads, so such a step did not go
// wrong. In any other mode nothing is marked. A change that the user was asked about is not
// marked either; what they answered stands with the question.
func (h *Head) reading(handle Session, in <-chan Event) <-chan Event {
	if h.needs.Engine.Modes == nil {
		return in
	}
	modes := h.needs.Engine.Modes(handle)
	quiet, ok := least(modes.List)
	if !ok {
		return in
	}
	out := make(chan Event)
	go func() {
		defer close(out)
		now := modes.Now
		var steps pair.Steps
		for ev := range in {
			switch ev.Kind {
			case ModeChanged:
				now = cmp.Or(ev.PermissionMode, now)
			case TextPiece:
				steps.Said()
			case Asked:
				if ev.Question.Plan == "" { // that one is about no step
					steps.Asks()
				}
			case ActivityStep:
				a := &ev.Activity
				failed := a.State == ActivityFailed
				refused := steps.Told(cmp.Or(a.ID, a.Title), a.Title, a.Output, failed || a.State == ActivityDone, failed)
				a.Declined = a.Declined || refused && now == quiet
			}
			out <- ev // incoming reads to the end
		}
	}()
	return out
}
