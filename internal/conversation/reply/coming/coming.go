package coming

import "sync"

// Saver saves the newest state of something, one save at a time. Whoever offers a state
// never waits for the disk; of the states that are offered during a save only the last one
// is saved.
type Saver[T any] struct {
	save func(T)

	mu    sync.Mutex
	quiet *sync.Cond // no save runs any more
	next  *T
	busy  bool
	ended bool
}

// New returns a saver that has nothing to save yet.
func New[T any](save func(T)) *Saver[T] {
	s := &Saver[T]{save: save}
	s.quiet = sync.NewCond(&s.mu)
	return s
}

// Offer gives the state as it is now. Nobody may change it afterwards.
func (s *Saver[T]) Offer(now T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.next = &now
	if !s.busy {
		s.busy = true
		go s.run()
	}
}

func (s *Saver[T]) run() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.next != nil {
		now := *s.next
		s.next = nil
		s.mu.Unlock()
		s.save(now)
		s.mu.Lock()
	}
	s.busy = false
	s.quiet.Broadcast()
}

// End waits for a save that runs. After it nothing is saved any more, so that the end of
// the reply, which is saved next, is not replaced by something older.
func (s *Saver[T]) End() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended, s.next = true, nil
	for s.busy {
		s.quiet.Wait()
	}
}

// Wait lets the last offered checkpoint reach the store before a change of session.
func (s *Saver[T]) Wait() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.busy {
		s.quiet.Wait()
	}
}
