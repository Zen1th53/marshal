package tui

import (
	"sync/atomic"
	"time"
)

// interval is how often a view reads again. The view's own loop reads it while
// another goroutine may change it.
type interval struct{ every atomic.Int64 }

func newInterval(every time.Duration) *interval {
	i := &interval{}
	i.set(every)
	return i
}

func (i *interval) get() time.Duration      { return time.Duration(i.every.Load()) }
func (i *interval) set(every time.Duration) { i.every.Store(int64(every)) }
