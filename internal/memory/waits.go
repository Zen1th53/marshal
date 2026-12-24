package memory

import (
	"context"
	"slices"
	"time"
)

// lookAgain is how often WaitingChanged looks.
const lookAgain = 2 * time.Second

// WaitingChanged sends a signal each time when Waiting has another answer than
// before: a proposal came, was changed, or was answered, also in another window or
// by another process. Signals that are not taken become one. It is closed when ctx ends.
func (h *Head) WaitingChanged(ctx context.Context) <-chan struct{} {
	return h.waitingChanged(ctx, lookAgain)
}

func (h *Head) waitingChanged(ctx context.Context, every time.Duration) <-chan struct{} {
	changed := make(chan struct{}, 1)
	before := h.waitingNow()
	go func() {
		defer close(changed)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			now := h.waitingNow()
			if slices.Equal(now, before) {
				continue
			}
			before = now
			select {
			case changed <- struct{}{}:
			default: // the last one still waits to be taken
			}
		}
	}()
	return changed
}

// waitingNow says what waits, only to compare it. What cannot be read is left out:
// one damaged memory must not hide the others, and a signal too many does no harm.
func (h *Head) waitingNow() []string {
	waiting, _ := h.Waiting()
	var now []string
	for _, c := range waiting {
		state := c.ID + " " + c.Changed.Format(time.RFC3339Nano)
		if c.Replaces != nil { // it is shown beside the proposal
			state += " " + c.Replaces.Changed.Format(time.RFC3339Nano)
		}
		now = append(now, state)
	}
	return now
}
