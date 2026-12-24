package changed

import (
	"context"
	"sync"
)

// Bell wakes everybody who listens. The zero value is ready.
type Bell struct {
	mu        sync.Mutex
	listeners map[chan struct{}]bool
}

// Ring wakes every listener and never waits for one. Several rings before a
// listener looks are one signal for it.
func (b *Bell) Ring() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.listeners {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Listen returns a channel with the signals, which is closed when ctx ends.
func (b *Bell) Listen(ctx context.Context) <-chan struct{} {
	c := make(chan struct{}, 1)
	b.mu.Lock()
	if b.listeners == nil {
		b.listeners = map[chan struct{}]bool{}
	}
	b.listeners[c] = true
	b.mu.Unlock()
	context.AfterFunc(ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.listeners, c)
		close(c)
	})
	return c
}
