package workerlog

import (
	"bytes"
	"context"
	"io"
	"sync"
)

// ViewLimit is the usual size of one client's buffer. It holds several final
// records of the largest size an attempt keeps.
const ViewLimit = 4 << 20

// viewPiece bounds how far one write can grow a buffer past its limit.
const viewPiece = 64 << 10

// Viewers copies a worker's live output to the clients that watch it. Write
// never waits for a client: each one has its own bounded buffer, and a client
// that reads too slowly loses the oldest lines and is told how many. Only this
// live copy may lose lines; what must be kept belongs in an Attempt.
//
// The zero value is ready to use.
type Viewers struct {
	mu      sync.Mutex
	views   map[*View]struct{}
	midLine bool
	ended   bool
}

// Attach adds a client whose buffer holds at most limit bytes of whole lines.
// A limit of zero or less means ViewLimit. The client sees the lines that
// start after it attached; earlier output is neither shown nor counted.
func (s *Viewers) Attach(limit int) *View {
	if limit <= 0 {
		limit = ViewLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := &View{limit: limit, wake: make(chan struct{}, 1), dropLine: s.midLine, ended: s.ended}
	if !s.ended {
		if s.views == nil {
			s.views = map[*View]struct{}{}
		}
		s.views[v] = struct{}{}
	}
	return v
}

// Write gives p to every attached client. It always accepts all of p, so it
// can stand behind a process's output without ever stopping it.
func (s *Viewers) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(p) == 0 || s.ended {
		return len(p), nil
	}
	s.midLine = p[len(p)-1] != '\n'
	for v := range s.views {
		if !v.write(p) {
			delete(s.views, v)
		}
	}
	return len(p), nil
}

// Close ends the output. A last line without a newline counts as a line.
// Clients can still read what their buffers hold, then get io.EOF.
func (s *Viewers) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return nil
	}
	s.ended = true
	for v := range s.views {
		if s.midLine {
			v.write([]byte{'\n'})
		}
		v.end()
	}
	s.views = nil
	return nil
}

// Batch is a run of output for one client.
type Batch struct {
	// Skipped counts the lines that were lost just before Lines.
	Skipped int64
	// Lines holds whole lines, each ending in a newline. It may be empty when
	// Skipped is not zero.
	Lines []byte
}

// View is one client's buffer. One goroutine at a time may call Next.
type View struct {
	limit int
	wake  chan struct{}

	mu  sync.Mutex
	buf []byte
	// buf[start:whole] holds whole lines and buf[whole:] the unfinished one.
	start, whole int
	// dropLine discards input up to the next newline.
	dropLine bool
	skipped  int64
	ended    bool
	detached bool
}

// write reports false once the client has gone.
func (v *View) write(p []byte) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.detached {
		return false
	}
	piece := min(viewPiece, v.limit)
	for len(p) > 0 {
		n := min(piece, len(p))
		v.add(p[:n])
		p = p[n:]
	}
	if v.whole > v.start || v.skipped > 0 {
		v.signal()
	}
	return true
}

func (v *View) add(p []byte) {
	if v.dropLine {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			return
		}
		v.dropLine = false
		p = p[i+1:]
	}
	if v.start >= v.limit {
		v.buf = v.buf[:copy(v.buf, v.buf[v.start:])]
		v.whole -= v.start
		v.start = 0
	}
	if i := bytes.LastIndexByte(p, '\n'); i >= 0 {
		v.whole = len(v.buf) + i + 1
	}
	v.buf = append(v.buf, p...)

	keep := len(v.buf) - v.limit
	if keep <= v.start {
		return
	}
	if keep <= v.whole {
		// Drop the oldest whole lines, up to the first line that starts at
		// keep or later.
		next := keep + bytes.IndexByte(v.buf[keep-1:v.whole], '\n')
		v.skipped += int64(bytes.Count(v.buf[v.start:next], []byte{'\n'}))
		v.start = next
		return
	}
	// The unfinished line alone is over the limit: it can never be shown
	// whole, and every line before it had to go to make room for it.
	v.skipped += int64(bytes.Count(v.buf[v.start:v.whole], []byte{'\n'})) + 1
	v.buf, v.start, v.whole = v.buf[:0], 0, 0
	v.dropLine = true
}

func (v *View) end() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ended = true
	v.signal()
}

func (v *View) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// Next waits for output and returns everything the buffer holds. It returns
// io.EOF once the output ended, or the client detached, and nothing is left.
// The buffer is not locked while the caller sends the batch to its client.
func (v *View) Next(ctx context.Context) (Batch, error) {
	for {
		if batch, ok, done := v.take(); ok {
			return batch, nil
		} else if done {
			return Batch{}, io.EOF
		}
		select {
		case <-v.wake:
		case <-ctx.Done():
			return Batch{}, ctx.Err()
		}
	}
}

func (v *View) take() (batch Batch, ok, done bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.whole == v.start && v.skipped == 0 {
		return Batch{}, false, v.ended || v.detached
	}
	batch = Batch{Skipped: v.skipped, Lines: v.buf[v.start:v.whole:v.whole]}
	// The caller now owns the old array, so the unfinished line moves out.
	v.buf = append([]byte(nil), v.buf[v.whole:]...)
	v.start, v.whole, v.skipped = 0, 0, 0
	return batch, true, false
}

// Detach drops the client and frees its buffer. A waiting Next returns io.EOF.
func (v *View) Detach() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.detached = true
	v.buf, v.start, v.whole, v.skipped = nil, 0, 0, 0
	v.signal()
}
