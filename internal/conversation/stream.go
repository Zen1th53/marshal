package conversation

import (
	"context"
	"time"
)

// Follow gives the running turn of a conversation to one more window: first
// everything that has arrived of it, then the rest as it comes. The stream ends
// like the one of Take. It returns false when no turn runs; the turn is then
// saved, and Open has it. Any number can follow, and a slow one holds up neither
// the turn nor the others. The end of ctx ends only the following, not the turn;
// the stream is then closed without a last event.
func (h *Head) Follow(ctx context.Context, conversation string) (<-chan Event, bool) {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live == nil {
		return nil, false
	}
	events := make(chan Event)
	go func() {
		defer close(events)
		for place := 0; ; place++ {
			ev, more := live.told.At(ctx, place)
			if !more {
				return
			}
			select {
			case events <- live.current(ev):
			case <-ctx.Done():
				return
			}
		}
	}()
	return events, true
}

// deliver writes a turn to the caller of Take. That caller reads to the end,
// however slowly; only one whose own context has ended may be gone.
func (live *running) deliver(caller context.Context, events chan<- Event) {
	defer close(events)
	left := false
	for place := 0; ; place++ {
		// The turn always ends, so this does not wait for ever.
		ev, more := live.told.At(context.Background(), place)
		if !more {
			return
		}
		if left && ev.Kind != Finished && ev.Kind != Failed {
			continue
		}
		ev = live.current(ev)
		select {
		case events <- ev:
			continue
		case <-caller.Done():
		}
		wait := time.NewTimer(time.Second)
		select {
		case events <- ev:
		case <-wait.C:
			left = true
		}
		wait.Stop()
	}
}

// current adds to a question the answer it has got in the meantime.
func (live *running) current(ev Event) Event {
	if ev.Kind == Asked {
		ev.Question.Answer, ev.Question.Words = live.given(ev.Question.ID)
	}
	return ev
}
