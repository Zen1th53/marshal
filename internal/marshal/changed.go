package marshal

import (
	"context"
	"sync"
)

// How a window hears of what was changed in the other one. The conversations tell their
// news themselves.

// changed signals that something of the work, the memory, the copies or a report is
// different. It ends with ctx, and signals that nobody has taken become one.
func (r *root) changed(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	var all sync.WaitGroup
	for _, in := range []<-chan struct{}{r.work.Changed(ctx), r.memory.Changed(ctx), r.opened.CopiesChanged(ctx), r.install.Changed(ctx)} {
		all.Go(func() {
			for range in {
				select {
				case out <- struct{}{}:
				default:
				}
			}
		})
	}
	go func() {
		all.Wait()
		close(out)
	}()
	return out
}
