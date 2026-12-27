package marshal

import (
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/web"
)

// silence is how long an engine says nothing, and whether its process still runs.
type silence struct {
	since time.Time
	alive bool
}

// withSilence tells the page also of an engine that says nothing for long. The reader reads to
// the end or ends ctx.
func (r *root) withSilence(ctx context.Context, in <-chan web.Event) <-chan web.Event {
	out := make(chan web.Event)
	go func() {
		defer close(out)
		give := func(e web.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		}
		look := time.NewTicker(r.quiet / 4)
		defer look.Stop()
		at := "" // the conversation
		told := map[conversation.Seat]silence{}
		for {
			select {
			case e, more := <-in:
				if !more {
					return
				}
				if e.Conversation != "" {
					at = e.Conversation
				}
				give(e)
			case <-look.C:
				for _, seat := range []conversation.Seat{conversation.SeatLead, conversation.SeatSecond} {
					now, long := r.silenceOf(at, seat)
					if !long || told[seat] == now {
						continue
					}
					told[seat] = now
					give(web.Event{Kind: web.Progress, Conversation: at, Second: seat == conversation.SeatSecond, SilentFor: time.Since(now.since), ProcessAlive: &now.alive})
				}
			}
		}
	}()
	return out
}

// silenceOf is false while an engine speaks or waits for the user.
func (r *root) silenceOf(id string, seat conversation.Seat) (s silence, long bool) {
	r.heard.mu.Lock()
	news, runs := r.heard.quiet[id]
	asks := slices.ContainsFunc(r.heard.waiting, func(q waitingQuestion) bool { return q.Conversation == id })
	r.heard.mu.Unlock()
	if !runs || asks {
		return silence{}, false
	}
	since, alive, known := news.EngineStatus(seat)
	return silence{since, alive}, known && time.Since(since) >= r.quiet
}
