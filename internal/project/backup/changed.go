package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
)

// Changed sends a signal each time when another copy is there than before, or one is
// gone or was cleaned, whoever did it. What this Shelf does itself is told at once; for the
// rest it looks that often. Signals that are not taken become one. It is closed when ctx ends.
func (s *Shelf) Changed(ctx context.Context, every time.Duration) <-chan struct{} {
	changed := make(chan struct{}, 1)
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	if s.wakes == nil {
		s.wakes = map[chan struct{}]bool{}
	}
	s.wakes[wake] = true
	s.mu.Unlock()
	before, known := s.names()
	go func() {
		defer close(changed)
		defer func() {
			s.mu.Lock()
			delete(s.wakes, wake)
			s.mu.Unlock()
		}()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-wake:
			}
			now, ok := s.names()
			if !ok || known && slices.Equal(now, before) {
				continue
			}
			before, known = now, true
			select {
			case changed <- struct{}{}:
			default: // the last one still waits to be taken
			}
		}
	}()
	return changed
}

// wake lets every Changed look now.
func (s *Shelf) wake() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for w := range s.wakes {
		select {
		case w <- struct{}{}:
		default: // it is about to look
		}
	}
}

// names are the files of the copies with their sizes and times: one that was cleaned has
// others. So none has to be opened. It is false when the folder cannot be read.
func (s *Shelf) names() ([]string, bool) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist)
	}
	var all []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			size, at := int64(-1), int64(0)
			if info, err := e.Info(); err == nil {
				size, at = info.Size(), info.ModTime().UnixNano()
			}
			all = append(all, fmt.Sprint(e.Name(), " ", size, " ", at))
		}
	}
	return all, true
}
