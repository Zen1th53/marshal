package engines

import (
	"context"
	"sync"
	"time"
)

// lastCall is how long an event of a stopped reply waits for a reader.
const lastCall = 5 * time.Second

// queue takes the events of one reply without ever waiting, so that a slow
// window does not hold up the engine, and hands them on in order.
type queue struct {
	mu    sync.Mutex
	items []Event
	news  chan struct{}
}

func newQueue() *queue { return &queue{news: make(chan struct{}, 1)} }

func (q *queue) put(e Event) {
	q.mu.Lock()
	q.items = append(q.items, e)
	q.mu.Unlock()
	select {
	case q.news <- struct{}{}:
	default:
	}
}

func (q *queue) take() []Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := q.items
	q.items = nil
	return items
}

// pass hands the events on and closes out after the last one. When ctx has ended
// and nobody reads any more, the rest is dropped.
func (q *queue) pass(ctx context.Context, out chan<- Event) {
	defer close(out)
	for range q.news {
		for _, e := range q.take() {
			select {
			case out <- e:
			case <-ctx.Done():
				select {
				case out <- e:
				case <-time.After(lastCall):
					return
				}
			}
			if e.Kind == KindFinished || e.Kind == KindFailed {
				return
			}
		}
	}
}
