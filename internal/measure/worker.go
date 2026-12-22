// Package measure times what Marshal cannot look up anywhere: how long a
// worker prints nothing, how much memory its processes hold, and how long a
// provider's limit really lasts. It only measures. What it could not measure
// stays unknown, and no value is ever filled in.
package measure

import (
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

const (
	// firstLook is when a worker's memory is first read, lookEvery how often
	// after that. A worker that ends before the first look has no reading.
	firstLook = 5 * time.Second
	lookEvery = 30 * time.Second
)

// Worker measures one worker attempt from its launch to its end.
//
// Times come from the monotonic clock, so setting the clock or putting the
// computer to sleep does not make a silence longer.
type Worker struct {
	mu       sync.Mutex
	now      func() time.Time
	resident func(processgroup.Reference) (uint64, bool)
	first    time.Duration
	every    time.Duration

	launched Moment
	started  bool
	ended    bool
	last     time.Time // latest output, or the start of the latest process
	printed  bool
	longest  time.Duration
	trailing time.Duration
	roots    []processgroup.Reference
	peak     uint64
	looks    int
	stop     chan struct{}
}

// Result is what was measured of an attempt.
type Result struct {
	// Printed tells a worker that printed nothing at all from a quiet one.
	Printed bool
	// Longest is the longest completed silence: from the start of a process
	// or an output to the next output.
	Longest time.Duration
	// Trailing is the silence the attempt ended in. When the worker was
	// stopped it was cut off, and is only a lower bound.
	Trailing time.Duration
	// PeakBytes is the most resident memory the attempt's processes held
	// together at one look; it is unknown when Looks is 0.
	PeakBytes uint64
	Looks     int
}

// NewWorker starts measuring an attempt that is about to be launched. slept
// reports how long the computer has slept in total, or a negative value.
func NewWorker(slept func() time.Duration) *Worker {
	return newWorker(time.Now, slept, treeMemory, firstLook, lookEvery)
}

func newWorker(now func() time.Time, slept func() time.Duration, resident func(processgroup.Reference) (uint64, bool), first, every time.Duration) *Worker {
	return &Worker{now: now, resident: resident, first: first, every: every,
		launched: Moment{now(), slept()}, stop: make(chan struct{})}
}

// Launched is when the attempt was launched.
func (w *Worker) Launched() Moment { return w.launched }

// Started reports a process of the attempt. The time between two processes of
// one attempt is Marshal's own work and counts as nobody's silence.
func (w *Worker) Started(ref processgroup.Reference) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return
	}
	w.last = w.now()
	if ref.PID > 0 && ref.Start != "" {
		w.roots = append(w.roots, ref)
	}
	if !w.started {
		w.started = true
		go w.watch()
	}
}

// Output reports that the worker printed something. What it printed is never
// passed on.
func (w *Worker) Output() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended || w.last.IsZero() {
		return
	}
	now := w.now()
	w.longest = max(w.longest, now.Sub(w.last))
	w.last, w.printed = now, true
}

// Exited reports that the latest process ended while the attempt goes on.
// What Marshal does next is not the worker's silence.
func (w *Worker) Exited() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ended && !w.last.IsZero() {
		w.trailing, w.last = w.now().Sub(w.last), time.Time{}
	}
}

// End stops measuring. Only the first call counts.
func (w *Worker) End() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return
	}
	w.ended = true
	close(w.stop)
	if !w.last.IsZero() {
		w.trailing = w.now().Sub(w.last)
	}
}

// Result returns the measurements of an attempt that ended; false when no
// process of it was seen or it has not ended.
func (w *Worker) Result() (Result, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Result{Printed: w.printed, Longest: w.longest, Trailing: w.trailing, PeakBytes: w.peak, Looks: w.looks}, w.ended && w.started
}

// watch reads the memory of the attempt's processes until it ends.
func (w *Worker) watch() {
	timer := time.NewTimer(w.first)
	defer timer.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-timer.C:
			w.look()
			timer.Reset(w.every)
		}
	}
}

func (w *Worker) look() {
	w.mu.Lock()
	roots := append([]processgroup.Reference(nil), w.roots...)
	w.mu.Unlock()
	var total uint64
	seen := false
	var live []processgroup.Reference
	for _, root := range roots {
		// Reading takes a moment, so the lock is not held for it.
		if bytes, ok := w.resident(root); ok {
			total, seen = total+bytes, true
		}
		if running, err := processgroup.RunningReference(root); running || err != nil {
			live = append(live, root)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// A process that started during the look keeps its place.
	w.roots = append(live, w.roots[len(roots):]...)
	if seen && !w.ended {
		w.peak = max(w.peak, total)
		w.looks++
	}
}
