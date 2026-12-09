package tui

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// memoryAwaitingCache keeps, for the Board's From you row, how many records
// wait for the owner's confirmation. Painting never reads the store: a stale
// count is refreshed in the background at most every 10 seconds.
type memoryAwaitingCache struct {
	n       atomic.Int64
	checked atomic.Int64 // unix nanoseconds of the last refresh start
	mu      sync.Mutex
}

var memoryAwaitingCounts sync.Map // *Workspace -> *memoryAwaitingCache

func (w *Workspace) memoryAwaitingNow(now time.Time) int {
	if w == nil || w.store == nil || w.projectID == "" {
		return 0
	}
	v, _ := memoryAwaitingCounts.LoadOrStore(w, &memoryAwaitingCache{})
	c := v.(*memoryAwaitingCache)
	if last := c.checked.Load(); now.UnixNano()-last > int64(10*time.Second) && c.mu.TryLock() {
		c.checked.Store(now.UnixNano())
		go func() {
			defer c.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if n, err := w.store.CountMemoryAwaiting(ctx, w.projectID); err == nil {
				if int64(n) != c.n.Swap(int64(n)) {
					w.requestRepaint()
				}
			}
		}()
	}
	return int(c.n.Load())
}

// memoryAwaitingLine is the calm From you line when nothing else waits and
// saved records wait for the owner's confirmation.
func memoryAwaitingLine(n int) string {
	if n == 1 {
		return "nothing urgent · 1 saved rule waits for your confirmation (3, then a)"
	}
	return fmt.Sprintf("nothing urgent · %d saved rules wait for your confirmation (3, then a)", n)
}
