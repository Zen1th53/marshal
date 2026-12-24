package backup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
)

// Changed sends a signal each time when another copy is there than before, or one is
// gone, whoever did it. It looks that often. Signals that are not taken become one. It
// is closed when ctx ends.
func (s Shelf) Changed(ctx context.Context, every time.Duration) <-chan struct{} {
	changed := make(chan struct{}, 1)
	before, known := s.names()
	go func() {
		defer close(changed)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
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

// names are the files of the copies. A copy never changes once it has its name, so
// none has to be opened. It is false when the folder cannot be read.
func (s Shelf) names() ([]string, bool) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist)
	}
	var all []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			all = append(all, e.Name())
		}
	}
	return all, true
}
