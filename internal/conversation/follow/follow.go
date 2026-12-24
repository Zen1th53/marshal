package follow

import (
	"context"
	"sync"
)

// Told keeps everything one turn has told, in order. Adding never waits for a
// reader, and each reader has its own place, so a slow one holds up nobody.
type Told[E any] struct {
	mu    sync.Mutex
	all   []E
	ended bool
	news  chan struct{} // closed and replaced when something was added
}

// New returns an empty one.
func New[E any]() *Told[E] { return &Told[E]{news: make(chan struct{})} }

// Add adds one event. After End it does nothing.
func (t *Told[E]) Add(e E) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.all = append(t.all, e)
	close(t.news)
	t.news = make(chan struct{})
}

// End adds the last event; nothing comes after it. It is called once.
func (t *Told[E]) End(last E) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.all = append(t.all, last)
	t.ended = true
	close(t.news)
}

// At returns the event at a place, counted from 0, and waits when it has not
// come yet. It returns false after the last event and when ctx ends.
func (t *Told[E]) At(ctx context.Context, place int) (E, bool) {
	for {
		t.mu.Lock()
		if place < len(t.all) {
			e := t.all[place]
			t.mu.Unlock()
			return e, true
		}
		ended, news := t.ended, t.news
		t.mu.Unlock()
		var none E
		if ended {
			return none, false
		}
		select {
		case <-news:
		case <-ctx.Done():
			return none, false
		}
	}
}
