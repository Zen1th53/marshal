//go:build linux || darwin

package process

import (
	"os"
	"syscall"
)

// identity binds a process number to the start time that the kernel recorded
// for it, so that a number that was given to another program is never signalled.
type identity struct {
	pid   int
	start string
}

// entry is one live process of the kernel's table. Zombies are left out: they
// hold nothing and cannot be stopped.
type entry struct {
	id            identity
	parent, group int
}

// family follows the processes that were proven to belong to one program. Once
// seen, an identity stays known after its father is gone.
type family struct {
	first int  // the number of the program itself, and of its group
	over  bool // nothing was left once
	known map[identity]bool
	live  []entry
}

func newFamily(first identity) *family {
	f := &family{first: first.pid, known: map[identity]bool{}}
	if first.pid > 1 && first.start != "" {
		f.known[first] = true
	}
	return f
}

func (f *family) refresh() error {
	table, err := processTable()
	if err != nil {
		return err
	}
	f.update(table)
	return nil
}

// update keeps the known processes that still run and adds their descendants
// and the members of the groups they lead.
func (f *family) update(table []entry) {
	children, groups := map[int][]entry{}, map[int][]entry{}
	var queue []entry
	for _, e := range table {
		children[e.parent] = append(children[e.parent], e)
		groups[e.group] = append(groups[e.group], e)
		if f.known[e.id] {
			queue = append(queue, e)
		}
	}
	// The program can have ended between two looks. The number of its group is
	// not given to another program while the group has members.
	if f.first > 1 && !f.over {
		queue = append(queue, groups[f.first]...)
	}
	leaders := map[int]bool{}
	for id := range f.known {
		leaders[id.pid] = true
	}
	f.live = nil
	self, seen := os.Getpid(), map[int]bool{}
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		if seen[e.id.pid] || e.id.pid <= 1 || e.id.pid == self {
			continue
		}
		seen[e.id.pid], leaders[e.id.pid] = true, true
		f.live = append(f.live, e)
		queue = append(queue, children[e.id.pid]...)
		// A group keeps its number while it has members. A verified member
		// proves that the number was not reused, also after its leader ended.
		if leaders[e.group] && e.group != syscall.Getpgrp() {
			queue = append(queue, groups[e.group]...)
		}
	}
	f.over = f.over || len(f.live) == 0
	// An engine starts many short tools; only live ones matter.
	clear(f.known)
	for _, e := range f.live {
		f.known[e.id] = true
	}
}

// signal reaches every live member whose identity still holds.
func (f *family) signal(s syscall.Signal) {
	for _, e := range f.live {
		if now, alive, err := identify(e.id.pid); err == nil && alive && now == e.id {
			_ = syscall.Kill(e.id.pid, s)
		}
	}
}
