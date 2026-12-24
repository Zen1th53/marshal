package memory

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// lookAgain is how often WaitingChanged and Changed look.
const lookAgain = 2 * time.Second

// WaitingChanged sends a signal each time when Waiting has another answer than
// before: a proposal came, was changed, or was answered, also in another window or
// by another process. Signals that are not taken become one. It is closed when ctx ends.
func (h *Head) WaitingChanged(ctx context.Context) <-chan struct{} {
	return h.waitingChanged(ctx, lookAgain)
}

func (h *Head) waitingChanged(ctx context.Context, every time.Duration) <-chan struct{} {
	return signals(ctx, every, h.waitingNow)
}

// Changed is WaitingChanged for all that a window shows of the memory: also when a
// memory was kept, edited or forgotten, and when Tell changed something.
func (h *Head) Changed(ctx context.Context) <-chan struct{} { return h.anyChanged(ctx, lookAgain) }

func (h *Head) anyChanged(ctx context.Context, every time.Duration) <-chan struct{} {
	return signals(ctx, every, h.allNow)
}

// signals looks again and again, and signals when look says something else than before.
func signals(ctx context.Context, every time.Duration, look func() []string) <-chan struct{} {
	changed := make(chan struct{}, 1)
	before := look()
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
			now := look()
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

// allNow is waitingNow for everything. A memory that went is not in it any more, so
// the list of those needs no look of its own.
func (h *Head) allNow() []string {
	if h.book == nil {
		return nil
	}
	var now []string
	for _, kept := range []bool{false, true} {
		all, _ := h.book.All(kept)
		for _, m := range all {
			now = append(now, fmt.Sprint(m.ID, " ", kept, " ", m.Changed.Format(time.RFC3339Nano)))
		}
	}
	slices.Sort(now) // two of the same time have no order of their own
	told, _ := h.choice()
	return append(now, string(told))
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
