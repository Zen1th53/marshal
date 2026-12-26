package memory

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/remember"
)

const (
	// askNews is how often WaitingChanged and Changed ask whether there is news. That
	// reads one small record, however much is remembered.
	askNews = 100 * time.Millisecond
	// lookAgain is how often they read everything, for what came without news.
	lookAgain = 2 * time.Second
)

// The record with which the tools of an engine, which are another process, tell the
// windows that a proposal came.
const (
	newsKind = "memory-news"
	newsKey  = "last"
)

// WaitingChanged asks the window to read Waiting again when a proposal may have
// arrived, changed or been answered. Pending signals become one. The channel
// closes when ctx ends.
func (h *Head) WaitingChanged(ctx context.Context) <-chan struct{} {
	return h.signals(ctx, lookAgain, h.waitingNow)
}

// Changed is WaitingChanged for all that a window shows of the memory: also when a
// memory was kept, edited or forgotten, and when Tell changed something.
func (h *Head) Changed(ctx context.Context) <-chan struct{} {
	return h.signals(ctx, lookAgain, h.allNow)
}

// signals always reports news because a window may have seen a proposal that
// came and went between polls. Periodic checks also catch changes without news.
func (h *Head) signals(ctx context.Context, every time.Duration, look func() []string) <-chan struct{} {
	changed := make(chan struct{}, 1)
	heard, looked := h.news(), time.Now() // before the look, so that nothing falls between
	before := look()
	go func() {
		defer close(changed)
		tick := time.NewTicker(min(every, askNews))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			news := h.news()
			hasNews := news != heard
			if !hasNews && time.Since(looked) < every {
				continue
			}
			heard, looked = news, time.Now()
			now := look()
			if !hasNews && slices.Equal(now, before) {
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

// news is another text after each change in this process and after each proposal of an
// engine. When it cannot be read, the look at everything finds the change.
func (h *Head) news() string {
	if h.book == nil {
		return ""
	}
	r, _, _ := h.needs.Store.Get(newsKind, newsKey)
	return fmt.Sprint(h.changes.Load(), " ", string(r.Bytes))
}

// tellNews lets the windows of another process know of a proposal at once. Without it
// they find it a little later, so an error does not matter.
func (h *Head) tellNews(m remember.Memory) {
	what := m.ID + " " + m.Changed.Format(time.RFC3339Nano)
	_ = h.needs.Store.Put(Record{Kind: newsKind, Key: newsKey, Bytes: []byte(what), Time: time.Now().UTC()})
}

// counted counts every change that goes through a store.
func (h *Head) counted(s Store) Store {
	put, remove := s.Put, s.Delete
	s.Put = func(r Record) error { defer h.changes.Add(1); return put(r) }
	s.Delete = func(kind, key string) error { defer h.changes.Add(1); return remove(kind, key) }
	return s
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
