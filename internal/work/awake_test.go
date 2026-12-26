//go:build external

package work

import (
	"sync/atomic"
	"testing"
)

// The computer stays awake while an engine works, not while a worker is paused.
func TestAwake(t *testing.T) {
	b := newBench(t)
	var on atomic.Bool
	b.awake.Start = func() func() { on.Store(true); return func() { on.Store(false) } }
	b.scripted(func(_, _ string, stop <-chan struct{}) string { <-stop; return "" })
	id := b.start(BuildOrder{Task: Task{Title: "Long"}})
	until(t, "the work", on.Load)
	b.Pause(id)
	until(t, "the rest", func() bool { return !on.Load() })
	b.Resume(id)
	until(t, "the work again", on.Load)
	b.Stop(id)
	until(t, "the end", func() bool { return b.run(id).State == RunStopped && !on.Load() })
}
