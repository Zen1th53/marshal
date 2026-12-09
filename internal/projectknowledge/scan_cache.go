package projectknowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// sourceDirs opens each directory of a sorted path list once, from its
// parent, and refuses a symlinked or non-directory parent, as readFile's
// per-component checks do. Resolving every path from the root cost one
// openat per component per file (and EvalSymlinks per file), which on a
// large repository was most of a scan.
type sourceDirs struct {
	root  *os.Root
	stack []sourceDir
}

type sourceDir struct {
	path string
	root *os.Root
}

func (d *sourceDirs) close() {
	for _, entry := range d.stack {
		_ = entry.root.Close()
	}
	d.stack = nil
}

// dir returns the handle for a slash-separated directory, or nil when a
// component is missing, a symlink or not a directory.
func (d *sourceDirs) dir(dir string) (*os.Root, error) {
	if dir == "." || dir == "" {
		return d.root, nil
	}
	for len(d.stack) > 0 {
		top := d.stack[len(d.stack)-1]
		if top.path == dir {
			return top.root, nil
		}
		if strings.HasPrefix(dir, top.path+"/") {
			break
		}
		_ = top.root.Close()
		d.stack = d.stack[:len(d.stack)-1]
	}
	parent, rel, opened := d.root, dir, ""
	if len(d.stack) > 0 {
		top := d.stack[len(d.stack)-1]
		parent, rel, opened = top.root, dir[len(top.path)+1:], top.path+"/"
	}
	for _, name := range strings.Split(rel, "/") {
		st, err := parent.Lstat(name)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return nil, nil
		}
		next, err := parent.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		opened += name
		d.stack = append(d.stack, sourceDir{path: opened, root: next})
		opened += "/"
		parent = next
	}
	return parent, nil
}

// lstat returns the entry's info and its directory handle, or nil info when
// the path is absent or passes through a symlink.
func (d *sourceDirs) lstat(path string) (os.FileInfo, *os.Root, error) {
	dir, err := d.dir(filepath.ToSlash(filepath.Dir(path)))
	if err != nil || dir == nil {
		return nil, nil, err
	}
	st, err := dir.Lstat(filepath.Base(path))
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	return st, dir, err
}

// read reads a regular file listed by lstat, refusing a swapped file.
func (d *sourceDirs) read(dir *os.Root, path string, st os.FileInfo) ([]byte, error) {
	f, err := dir.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(st, opened) {
		return nil, ErrStale
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	return data, nil
}

// scanFact is what a scan learns from one file's bytes. It is reused while
// the file's device, inode, mode, size, modification and change times are
// unchanged: the kernel moves the change time on every write and it cannot
// be set back by an unprivileged process.
type scanFact struct {
	key      statKey
	hash     string
	size     int
	lines    int
	textOK   bool // valid UTF-8 without NUL
	verdict  int8 // 0 unknown, 1 safe, -1 unsafe (classification)
	tooLarge bool
}

type statKey struct {
	dev, ino     uint64
	mode         os.FileMode
	size         int64
	mtime, ctime int64
}

func statKeyOf(st os.FileInfo) (statKey, bool) {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return statKey{}, false
	}
	return statKey{dev: uint64(sys.Dev), ino: uint64(sys.Ino), mode: st.Mode(), size: st.Size(), mtime: st.ModTime().UnixNano(), ctime: statCtime(sys)}, true
}

// racyScanWindow: a file changed this close to the scan may change again
// within one timestamp tick, so its facts are not kept.
var racyScanWindow = 2 * time.Second

// maxScanRoots bounds the cache to the project and a few task worktrees.
const maxScanRoots = 8

var scanFacts = struct {
	sync.Mutex
	roots map[string]map[string]scanFact
	order []string
}{roots: map[string]map[string]scanFact{}}

// scanRun reads one published map and builds the next; see finish.
type scanRun struct {
	root  string
	prev  map[string]scanFact
	next  map[string]scanFact
	start time.Time
}

func beginScan(root string) *scanRun {
	scanFacts.Lock()
	prev := scanFacts.roots[root]
	scanFacts.Unlock()
	return &scanRun{root: root, prev: prev, next: make(map[string]scanFact, len(prev)), start: time.Now()}
}

func (r *scanRun) lookup(path string, st os.FileInfo) (scanFact, bool) {
	key, ok := statKeyOf(st)
	if !ok {
		return scanFact{}, false
	}
	fact, ok := r.prev[path]
	if !ok || fact.key != key {
		return scanFact{}, false
	}
	r.next[path] = fact
	return fact, true
}

func (r *scanRun) store(path string, st os.FileInfo, fact scanFact) {
	key, ok := statKeyOf(st)
	if !ok {
		return
	}
	limit := r.start.Add(-racyScanWindow).UnixNano()
	if key.mtime > limit || key.ctime > limit {
		return
	}
	fact.key = key
	r.next[path] = fact
}

// finish publishes what a complete scan saw (dropping deleted files) or
// merges what an interrupted one learned, so a retry continues.
func (r *scanRun) finish(complete bool) {
	scanFacts.Lock()
	defer scanFacts.Unlock()
	next := r.next
	if !complete {
		merged := make(map[string]scanFact, len(scanFacts.roots[r.root])+len(r.next))
		for path, fact := range scanFacts.roots[r.root] {
			merged[path] = fact
		}
		for path, fact := range r.next {
			merged[path] = fact
		}
		next = merged
	}
	if _, ok := scanFacts.roots[r.root]; !ok {
		scanFacts.order = append(scanFacts.order, r.root)
		if len(scanFacts.order) > maxScanRoots {
			delete(scanFacts.roots, scanFacts.order[0])
			scanFacts.order = scanFacts.order[1:]
		}
	}
	scanFacts.roots[r.root] = next
}

func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
