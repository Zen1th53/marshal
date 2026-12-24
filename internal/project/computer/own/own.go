package own

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

// Every is the shortest time between two readings.
const Every = 30 * time.Second

// Memory is what Marshal holds together with all programs below it: engines,
// their helpers and checks. What several programs share is counted for each.
type Memory struct {
	Bytes    uint64
	Programs int // Marshal is one of them
}

// Reader reads it again and again. It is for one goroutine.
type Reader struct {
	list  func(context.Context) string // a line for each program: its number, its father's, KiB
	at    time.Time
	last  Memory
	known bool
}

// New returns a reader for this program.
func New() *Reader { return &Reader{list: list} }

// WithoutPrograms keeps the reader from starting a program.
func (r *Reader) WithoutPrograms() {
	if startsOne {
		r.list = nil
	}
}

// Read returns the last reading, and makes a new one when that is old.
func (r *Reader) Read(ctx context.Context) (Memory, bool) {
	if r.list != nil && (r.at.IsZero() || time.Since(r.at) >= Every) {
		r.last, r.known = below(os.Getpid(), r.list(ctx))
		r.at = time.Now()
	}
	return r.last, r.known
}

// below adds up a program and everything that it started.
func below(root int, out string) (Memory, bool) {
	size, sons := map[int]uint64{}, map[int][]int{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, no := strconv.Atoi(f[0])
		father, neither := strconv.Atoi(f[1])
		kib, nor := strconv.ParseUint(f[2], 10, 40)
		if no == nil && neither == nil && nor == nil && pid != father {
			size[pid] = kib << 10
			sons[father] = append(sons[father], pid)
		}
	}
	if _, there := size[root]; !there {
		return Memory{}, false
	}
	var m Memory
	seen := map[int]bool{}
	for next := []int{root}; len(next) > 0; next = next[1:] {
		if pid := next[0]; !seen[pid] {
			seen[pid] = true
			m.Bytes += size[pid]
			m.Programs++
			next = append(next, sons[pid]...)
		}
	}
	return m, true
}
