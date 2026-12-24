package changes

import (
	"context"
	"sync"
)

// Board passes news on to everyone who watches. The zero value is ready.
type Board[T any] struct {
	mu       sync.Mutex
	watchers map[*watcher[T]]bool
}

// watcher holds the news that one reader has not taken yet, the oldest first and
// at most one for each id.
type watcher[T any] struct {
	waiting []news[T]
	ring    chan struct{} // holds one signal while something is waiting
}

type news[T any] struct {
	id   string
	what T
}

// Tell passes on what is new about id. It never waits for a reader: one who is
// slow gets only the latest about each id.
func (b *Board[T]) Tell(id string, what T) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for w := range b.watchers {
		for i, n := range w.waiting {
			if n.id == id {
				w.waiting = append(w.waiting[:i], w.waiting[i+1:]...)
				break
			}
		}
		w.waiting = append(w.waiting, news[T]{id, what})
		select {
		case w.ring <- struct{}{}:
		default:
		}
	}
}

// Watch returns everything told from now on. The channel is closed once ctx ends.
func (b *Board[T]) Watch(ctx context.Context) <-chan T {
	w := &watcher[T]{ring: make(chan struct{}, 1)}
	b.mu.Lock()
	if b.watchers == nil {
		b.watchers = map[*watcher[T]]bool{}
	}
	b.watchers[w] = true
	b.mu.Unlock()

	out := make(chan T)
	go func() {
		defer close(out)
		defer func() {
			b.mu.Lock()
			delete(b.watchers, w)
			b.mu.Unlock()
		}()
		for {
			what, ok := b.next(w)
			if !ok {
				select {
				case <-w.ring:
					continue
				case <-ctx.Done():
					return
				}
			}
			select {
			case out <- what:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// next takes the oldest waiting news of w.
func (b *Board[T]) next(w *watcher[T]) (what T, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(w.waiting) == 0 {
		return what, false
	}
	what = w.waiting[0].what
	w.waiting = w.waiting[1:]
	return what, true
}
