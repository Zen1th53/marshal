package nativehistory

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// LiveScan belongs to a single live session. Watch a bounded set of paths
// between full reconciliations, regardless of the size of the provider's
// history. Stat hints never supply content or bypass the capture's checks.
// Exit and explicit captures use Sync unconditionally.
type LiveScan struct {
	last   time.Time
	files  map[string]fileStamp
	recent [8]recentFile
}

type recentFile struct {
	path     string
	modified time.Time
}

type fileStamp struct {
	size     int64
	modified time.Time
}

func stamp(path string) fileStamp {
	if fi, err := os.Lstat(path); err == nil {
		return fileStamp{fi.Size(), fi.ModTime()}
	}
	return fileStamp{}
}

// remember is called by the existing walk, with metadata it already has.
func (s *LiveScan) remember(path string, info os.FileInfo) {
	if s == nil {
		return
	}
	f := recentFile{path, info.ModTime()}
	for i, old := range s.recent {
		if f.modified.After(old.modified) {
			copy(s.recent[i+1:], s.recent[i:])
			s.recent[i] = f
			break
		}
	}
}

func (s *LiveScan) watch(path string) {
	if path == "" {
		return
	}
	if _, ok := s.files[path]; !ok {
		s.files[path] = stamp(path)
	}
}

func (s *LiveScan) changed(bound string) bool {
	if time.Since(s.last) >= 30*time.Second {
		return true
	}
	if bound != "" {
		if _, ok := s.files[bound]; !ok {
			return true
		}
	}
	for path, before := range s.files {
		if stamp(path) != before {
			return true
		}
	}
	return false
}

// SyncLive returns whether a collection ran. New conversations signal via
// their directory, appends via the bound file or a recent session. SQLite
// can write solely to the WAL. Record stamps before reading to avoid losing
// an append concurrent with the read.
func (c *Capture) SyncLive(ctx context.Context, s *LiveScan, bound string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if c.authorized != nil && !c.authorized(c.dir) {
		return false, nil
	}
	if !s.changed(bound) {
		return false, nil
	}
	*s = LiveScan{last: time.Now(), files: make(map[string]fileStamp)}
	s.watch(c.dir)
	s.watch(bound)
	for _, db := range []string{c.openCodeDB, c.antigravitySummaries, bound} {
		if db != "" && (db != bound || c.antigravity) {
			s.watch(db)
			s.watch(db + "-wal")
		}
	}
	if !c.claude && !c.antigravity && c.openCodeDB == "" {
		s.watch(filepath.Join(c.dir, s.last.Format("2006/01/02")))
	}
	c.live = s
	defer func() { c.live = nil }()
	err := c.Sync(ctx)
	for _, f := range s.recent {
		if f.path == "" {
			break
		}
		s.watch(filepath.Dir(f.path))
		if _, ok := s.files[f.path]; !ok {
			st := stamp(f.path)
			st.modified = f.modified
			s.files[f.path] = st
		}
		if c.antigravity {
			s.watch(f.path + "-wal")
		}
	}
	return true, err
}
