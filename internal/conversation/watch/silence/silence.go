package silence

import (
	"sync"
	"time"
)

type Pair struct {
	Lead, Second Stream
}

type Stream struct {
	mu      sync.Mutex
	current *attempt
}

type attempt struct {
	since time.Time
	alive func() bool
}

// Begin returns a clock reset tied to this send. A stream draining after
// cancellation cannot reset the clock of an engine that took over.
func (s *Stream) Begin(alive func() bool) func() {
	a := &attempt{since: time.Now(), alive: alive}
	s.mu.Lock()
	s.current = a
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		a.since = time.Now()
		s.mu.Unlock()
	}
}

func (s *Stream) End() {
	s.mu.Lock()
	s.current = nil
	s.mu.Unlock()
}

func (s *Stream) Status() (since time.Time, alive, known bool) {
	s.mu.Lock()
	a := s.current
	s.mu.Unlock()
	if a == nil {
		return
	}
	if a.alive != nil {
		alive, known = a.alive(), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != a {
		return time.Time{}, false, false
	}
	return a.since, alive, known
}
