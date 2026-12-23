//go:build linux || darwin

package processgroup

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ChildRecord identifies one child of a host and what runs below it, so that
// the next host can find what a crash left behind.
type ChildRecord struct {
	Program    string      `json:"program"` // file name only
	Supervisor Reference   `json:"supervisor"`
	Below      []Reference `json:"below,omitempty"`
}

func (r ChildRecord) refs() []Reference {
	return append([]Reference{r.Supervisor}, r.Below...)
}

// Children follows every supervised child of this process from its start until
// it was waited for.
type Children struct {
	save func([]ChildRecord) error
	quit chan struct{}
	done chan struct{}
	once sync.Once

	saving sync.Mutex // one save at a time, in order
	mu     sync.Mutex
	list   map[*exec.Cmd]*followedChild
	dirty  bool
}

type followedChild struct {
	record ChildRecord
	set    *ownedSet // nil until the child has started
}

// followed is the active list. Without one nothing is recorded.
var followed atomic.Pointer[Children]

// FollowChildren records the children that are started from now on with
// WrapOwned, WrapHeld or StartSession. It calls save, never twice at once, with
// the complete list whenever the list changes: before the start of a child
// returns, and when tools below it come and go. A failed save is repeated.
//
// Only one list can be active in a process. Close it when the host has ended
// its children.
func FollowChildren(save func([]ChildRecord) error) (*Children, error) {
	c := &Children{save: save, quit: make(chan struct{}), done: make(chan struct{}), list: map[*exec.Cmd]*followedChild{}}
	if !followed.CompareAndSwap(nil, c) {
		return nil, errors.New("the children of this process are already followed")
	}
	go c.run()
	return c, nil
}

// Close stops following. The last saved list stays as it is.
func (c *Children) Close() {
	c.once.Do(func() {
		followed.CompareAndSwap(c, nil)
		close(c.quit)
	})
	<-c.done
}

func (c *Children) run() {
	defer close(c.done)
	ticker := time.NewTicker(followInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.quit:
			c.flush()
			return
		case <-ticker.C:
			c.look()
			c.flush()
		}
	}
}

// look records what runs below the children now. One listing serves all.
func (c *Children) look() {
	c.mu.Lock()
	idle := len(c.list) == 0
	c.mu.Unlock()
	if idle {
		return
	}
	table, err := processTable()
	if err != nil {
		return // what is known stays recorded
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, child := range c.list {
		if child.set == nil {
			continue
		}
		child.set.update(table)
		below := child.set.refs(child.record.Supervisor)
		slices.SortFunc(below, func(a, b Reference) int {
			return cmp.Or(cmp.Compare(a.PID, b.PID), cmp.Compare(a.Start, b.Start))
		})
		if !slices.Equal(below, child.record.Below) {
			child.record.Below, c.dirty = below, true
		}
		// A long-lived worker starts many short tools; only live ones matter.
		child.set.known = map[Reference]bool{child.record.Supervisor: true}
		for _, ref := range below {
			child.set.known[ref] = true
		}
	}
}

// flush saves the list if it changed since the last save.
func (c *Children) flush() {
	c.saving.Lock()
	defer c.saving.Unlock()
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return
	}
	c.dirty = false
	records := make([]ChildRecord, 0, len(c.list))
	for _, child := range c.list {
		if child.set != nil {
			record := child.record
			record.Below = slices.Clone(record.Below)
			records = append(records, record)
		}
	}
	c.mu.Unlock()
	slices.SortFunc(records, func(a, b ChildRecord) int { return cmp.Compare(a.Supervisor.PID, b.Supervisor.PID) })
	if c.save(records) != nil {
		c.mu.Lock()
		c.dirty = true
		c.mu.Unlock()
	}
}

// noteWrapped remembers which commands are supervised. It is called before the
// supervisor takes the place of the command's own program.
func noteWrapped(cmd *exec.Cmd) {
	if c := followed.Load(); c != nil {
		c.mu.Lock()
		c.list[cmd] = &followedChild{record: ChildRecord{Program: filepath.Base(cmd.Path)}}
		c.mu.Unlock()
	}
}

func noteStarted(cmd *exec.Cmd) {
	c := followed.Load()
	if c == nil {
		return
	}
	c.mu.Lock()
	child := c.list[cmd]
	c.mu.Unlock()
	if child == nil {
		return // not supervised
	}
	ref, err := Identify(cmd)
	if err != nil || ref == (Reference{}) {
		return // already gone, or impossible to prove later
	}
	c.mu.Lock()
	child.record.Supervisor, child.set, c.dirty = ref, newOwnedSet(ref), true
	c.mu.Unlock()
	c.flush()
}

// noteEnded forgets a child that was waited for. Tools it left on purpose are
// not the host's any more, as for every worker that finishes by itself. A
// supervisor that was killed left them without a choice, so they are stopped.
func noteEnded(cmd *exec.Cmd) {
	c := followed.Load()
	if c == nil {
		return
	}
	c.mu.Lock()
	var orphaned ChildRecord
	if child := c.list[cmd]; child != nil && child.set != nil && killed(cmd) {
		orphaned = child.record
		orphaned.Below = slices.Clone(orphaned.Below)
	}
	c.mu.Unlock()
	if len(orphaned.Below) > 0 {
		StopLeftovers(context.Background(), []ChildRecord{orphaned})
	}
	c.mu.Lock()
	if child := c.list[cmd]; child != nil {
		delete(c.list, cmd)
		c.dirty = c.dirty || child.set != nil
	}
	c.mu.Unlock()
	c.flush()
}

// killed reports whether a signal ended the command's own process.
func killed(cmd *exec.Cmd) bool {
	if cmd.ProcessState == nil {
		return false
	}
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}

// Leftover is a child of an earlier host that still runs.
type Leftover struct {
	ChildRecord
	Running []Reference
	Reason  string
}

// RunningOf lists the recorded processes that still run, by their identity.
func RunningOf(records ...ChildRecord) ([]Reference, error) {
	table, err := processTable()
	if err != nil {
		return nil, err
	}
	var running []Reference
	for _, record := range records {
		for _, ref := range record.refs() {
			if ref.PID > 1 && slices.ContainsFunc(table, func(e processEntry) bool { return e.ref == ref }) {
				running = append(running, ref)
			}
		}
	}
	return running, nil
}

// StopLeftovers stops the recorded children of a host that has ended. The caller
// has proven that the host is gone and that the records are from this start of
// the machine. Only processes with a matching identity, and what runs below
// them, are signalled. It returns how many children it stopped and those that
// still run, with the reason.
func StopLeftovers(ctx context.Context, records []ChildRecord) (stopped int, left []Leftover) {
	for _, record := range records {
		running, err := RunningOf(record)
		if err == nil && len(running) == 0 {
			continue
		}
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = aboveSelf(record.refs())
		}
		if err == nil {
			_, err = StopOwned(record.Supervisor, StopOptions{Known: record.Below})
		}
		if err == nil {
			stopped++
			continue
		}
		if now, lookErr := RunningOf(record); lookErr == nil {
			running = now
		}
		left = append(left, Leftover{ChildRecord: record, Running: running, Reason: err.Error()})
	}
	return stopped, left
}

// aboveSelf refuses a stop that would reach this process: it can itself have
// been started from a terminal that a worker had opened.
func aboveSelf(refs []Reference) error {
	table, err := processTable()
	if err != nil {
		return err
	}
	set := newOwnedSet(refs...)
	set.update(table)
	parents := make(map[int]processEntry, len(table))
	for _, entry := range table {
		parents[entry.ref.PID] = entry
	}
	for pid, steps := os.Getppid(), 0; pid > 1 && steps < len(table); steps++ {
		entry, ok := parents[pid]
		if !ok {
			break
		}
		if set.running(entry.ref) {
			return errors.New("this Marshal was started from it")
		}
		pid = entry.parent
	}
	return nil
}
