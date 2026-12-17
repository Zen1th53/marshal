package hostwatch

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// GoCacheEvery is how long one go build cache measurement is shown
	// before opening the Host view measures it again.
	GoCacheEvery = 6 * time.Hour
	// GoCacheFileBudget is how many cache files one measurement counts. A
	// cache with more is shown as large, with the bytes counted so far.
	GoCacheFileBudget = 100_000
)

// GoCacheSize is one measurement of the go build cache.
type GoCacheSize struct {
	Bytes uint64
	// Large reports that the walk stopped at the file budget: Bytes is
	// what it counted, a lower bound.
	Large bool
}

// GoBuildCacheDir is where go keeps its build cache, without running go.
func GoBuildCacheDir() string {
	if d := os.Getenv("GOCACHE"); d != "" && d != "off" {
		return d
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "go-build")
}

// MeasureGoCache adds up the sizes of at most budget files under dir. It
// reads directory entries only, stops at the budget (Large) and fails when
// ctx ends.
func MeasureGoCache(ctx context.Context, dir string, budget int) (GoCacheSize, bool) {
	if dir == "" {
		return GoCacheSize{}, false
	}
	var size GoCacheSize
	files := 0
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if files >= budget {
			size.Large = true
			return fs.SkipAll
		}
		files++
		if info, err := d.Info(); err == nil {
			size.Bytes += uint64(info.Size())
		}
		return nil
	})
	return size, err == nil
}

// GoCacheGauge decides when the go build cache is measured. Walking a large
// cache costs tens of CPU seconds, so nothing measures it on a timer: only
// the Host view opening does, and not again within Every.
type GoCacheGauge struct {
	Every time.Duration

	mu      sync.Mutex
	open    bool
	at      time.Time
	running bool
	known   bool
	size    GoCacheSize
}

// Observe is told on every host sample whether the Host view is shown. It
// reports true, and marks a measurement running, only when the view has just
// opened, no measurement runs and the last one is older than Every. The
// caller then measures and calls Finish.
func (g *GoCacheGauge) Observe(open bool, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	opened := open && !g.open
	g.open = open
	every := g.Every
	if every <= 0 {
		every = GoCacheEvery
	}
	if !opened || g.running || !g.at.IsZero() && now.Sub(g.at) < every {
		return false
	}
	g.running, g.at = true, now
	return true
}

// Finish records the measurement Observe asked for. A failed one keeps the
// previous size and lets the next opening try again.
func (g *GoCacheGauge) Finish(size GoCacheSize, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = false
	if ok {
		g.size, g.known = size, true
	} else {
		g.at = time.Time{}
	}
}

// Size is the last measurement; known is false before the first one ends.
func (g *GoCacheGauge) Size() (size GoCacheSize, known bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.size, g.known
}
