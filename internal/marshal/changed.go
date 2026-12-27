package marshal

import (
	"context"
	"sync"
)

// How a window hears of what was changed in the other one. The conversations tell their
// news themselves.

// changed signals that something of the work, the memory, the copies, the project's tree or a
// report is different, and that a removal of Marshal begins or was refused. It ends with ctx, and
// signals that nobody has taken become one.
func (r *root) changed(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	var all sync.WaitGroup
	for _, in := range []<-chan struct{}{r.work.Changed(ctx), r.memory.Changed(ctx), r.opened.CopiesChanged(ctx), r.install.Changed(ctx), r.removals.watch(ctx), treeMoves(ctx, r)} {
		all.Go(func() {
			for range in {
				nudge(out)
			}
		})
	}
	go func() {
		all.Wait()
		close(out)
	}()
	return out
}

func treeMoves(ctx context.Context, r *root) <-chan struct{} {
	return relayUntil(ctx, r.watchTree(ctx), func(standing) struct{} { return struct{}{} })
}

// nudge never waits.
func nudge(to chan struct{}) {
	select {
	case to <- struct{}{}:
	default:
	}
}

// moved tells the page that the terminal changed how an engine stands, or what a limit has
// left. It must not tell of what the page itself asks for: the page would ask again.
type moved struct {
	mu      sync.Mutex
	windows map[chan struct{}]bool
}

func (m *moved) tell() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for w := range m.windows {
		nudge(w)
	}
}

func (m *moved) watch(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.windows == nil {
		m.windows = map[chan struct{}]bool{}
	}
	m.windows[out] = true
	context.AfterFunc(ctx, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.windows, out)
		close(out)
	})
	return out
}

// telling tells the page when a reply of the terminal has ended.
func telling[E any](m *moved, in <-chan E) <-chan E {
	out := make(chan E)
	go func() {
		defer close(out)
		defer m.tell()
		for e := range in {
			out <- e
		}
	}()
	return out
}
