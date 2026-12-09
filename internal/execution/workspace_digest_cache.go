package execution

import (
	"os"
	"sync"
	"syscall"
	"time"
)

// A file's content hash is reused only while its device, inode, mode, size,
// modification time and change time are all unchanged. The kernel sets the
// change time on every write and no unprivileged process can set it back,
// so a rewrite with a restored modification time still forces a new read.
// Marshal keeps these hashes itself instead of trusting Git's index, which
// any process in the worktree can rewrite.
type fileDigestKey struct {
	dev, ino     uint64
	mode         os.FileMode
	size         int64
	mtime, ctime int64
}

type fileDigest struct {
	key fileDigestKey
	sum [32]byte
}

// A file changed within racyDigestWindow of being hashed may change again
// with the same timestamps (coarse filesystem clocks), so it is not reused.
var racyDigestWindow = 2 * time.Second

// maxDigestRoots bounds the cache to the project, its integration checkout
// and the task worktrees of a run.
const maxDigestRoots = 16

type workspaceDigestCache struct {
	mu    sync.Mutex
	roots map[string]map[string]fileDigest
	order []string
}

var workspaceDigests = &workspaceDigestCache{roots: make(map[string]map[string]fileDigest)}

// digestRun reads from one published (never mutated) map and collects the
// entries this run saw. A run that completes replaces the root's map, which
// drops deleted files; a run cut short merges what it hashed, so a retry
// after the time limit continues instead of starting over.
type digestRun struct {
	cache *workspaceDigestCache
	root  string
	prev  map[string]fileDigest
	next  map[string]fileDigest
	start time.Time
	// stored counts the hashes this run added to the cache.
	stored int
}

func (c *workspaceDigestCache) begin(root string) *digestRun {
	c.mu.Lock()
	prev := c.roots[root]
	c.mu.Unlock()
	return &digestRun{cache: c, root: root, prev: prev, next: make(map[string]fileDigest, len(prev)), start: time.Now()}
}

func digestKey(info os.FileInfo) (fileDigestKey, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileDigestKey{}, false
	}
	return fileDigestKey{dev: uint64(st.Dev), ino: uint64(st.Ino), mode: info.Mode(), size: info.Size(),
		mtime: info.ModTime().UnixNano(), ctime: workspaceStatTimes(st)}, true
}

func (r *digestRun) lookup(rel string, info os.FileInfo) ([32]byte, bool) {
	key, ok := digestKey(info)
	if !ok {
		return [32]byte{}, false
	}
	entry, ok := r.prev[rel]
	if !ok || entry.key != key {
		return [32]byte{}, false
	}
	r.next[rel] = entry
	return entry.sum, true
}

func (r *digestRun) store(rel string, info os.FileInfo, sum [32]byte) {
	key, ok := digestKey(info)
	if !ok {
		return
	}
	limit := r.start.Add(-racyDigestWindow).UnixNano()
	if key.mtime > limit || key.ctime > limit {
		return
	}
	r.next[rel] = fileDigest{key: key, sum: sum}
	r.stored++
}

func (r *digestRun) finish(complete bool) {
	c := r.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !complete {
		if len(r.next) == 0 {
			return
		}
		current := c.roots[r.root]
		merged := make(map[string]fileDigest, len(current)+len(r.next))
		for rel, entry := range current {
			merged[rel] = entry
		}
		for rel, entry := range r.next {
			merged[rel] = entry
		}
		r.next = merged
	}
	if _, ok := c.roots[r.root]; !ok {
		c.order = append(c.order, r.root)
		if len(c.order) > maxDigestRoots {
			delete(c.roots, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.roots[r.root] = r.next
}
