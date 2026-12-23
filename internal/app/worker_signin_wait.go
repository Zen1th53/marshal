package app

import (
	"bytes"
	"sync"
	"time"
)

const (
	// signInQuiet is how long a worker must have said nothing after its
	// provider's refusal. A CLI that tries again by itself goes on talking.
	signInQuiet = 20 * time.Second
	// signInTail bounds the error output that is kept to be looked at.
	signInTail = 4096
)

// signInWatch notices a worker whose CLI says that its sign-in is refused and
// then waits instead of ending. It reads the CLI's error output only, never the
// worker's reply, and it keeps nothing after the worker.
type signInWatch struct {
	refused func(provider, text string) bool
	// records: the reply is a stream of JSON records, so plain text before the
	// first of them is the CLI's own. Antigravity can ask for a sign-in there.
	records bool

	mu   sync.Mutex
	tail []byte
	last time.Time
	told bool
}

func (s *signInWatch) output(stream string, data []byte, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = now
	if stream != "stderr" && !(s.records && !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{"))) {
		s.tail, s.records = nil, false // it works: what it complained about is over
		return
	}
	s.tail = append(s.tail, data...)
	if extra := len(s.tail) - signInTail; extra > 0 {
		s.tail = append(s.tail[:0], s.tail[extra:]...)
	}
}

// waits is true once: when the worker of provider is found waiting.
func (s *signInWatch) waits(provider string, now time.Time) bool {
	if s == nil || s.refused == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.told || len(s.tail) == 0 || now.Sub(s.last) < signInQuiet || !s.refused(provider, string(s.tail)) {
		return false
	}
	s.told = true
	return true
}
