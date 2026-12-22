//go:build linux || darwin

package processgroup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	ownedSupervisorArg = "__marshal_owned_group"

	// defaultStopGrace is how long StopOwned waits for the supervisor.
	defaultStopGrace = 5 * time.Second
	// forceWait bounds the forced stop that follows the grace period.
	forceWait = 2 * time.Second
	stopPoll  = 20 * time.Millisecond
)

func init() {
	if len(os.Args) > 3 && os.Args[1] == ownedSupervisorArg {
		number, millis, custom := strings.Cut(os.Args[2], ",")
		fd, err := strconv.Atoi(number)
		if err != nil || fd < 3 {
			os.Exit(125)
		}
		grace := workerGrace
		if custom {
			n, err := strconv.Atoi(millis)
			if err != nil || n <= 0 {
				os.Exit(125)
			}
			grace = time.Duration(n) * time.Millisecond
		}
		os.Exit(superviseOwned(os.Args[3:], watchLifeline(fd), grace))
	}
}

// WrapOwned makes a worker follow the lifetime of the process that starts it,
// SIGKILL included. A supervisor holds the read end of a pipe whose only
// write end stays in the caller: when the caller is gone, the supervisor
// stops the worker's process group and the tools that left it (on macOS those
// it has recorded) and exits.
//
// Files already in cmd.ExtraFiles reach the worker under the same descriptor
// numbers. Call WrapOwned after setting them; more files appended later would
// follow the pipe.
//
// Keep release and call it once the command has been waited for: it closes
// the pipe, so calling or losing it earlier stops the worker. Stop the command
// with StopOwned or SIGTERM. SIGKILL on the supervisor alone leaves the
// worker or its tools running.
func WrapOwned(cmd *exec.Cmd) (release func(), err error) { return wrapOwned(cmd, 0) }

// wrapOwned lets the worker finish for grace after it was asked to stop; zero
// is the usual time of a worker.
func wrapOwned(cmd *exec.Cmd, grace time.Duration) (release func(), err error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fd := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(append([]*os.File(nil), cmd.ExtraFiles...), reader)
	noteWrapped(cmd)
	lifeline := strconv.Itoa(fd)
	if grace > 0 {
		lifeline += "," + strconv.FormatInt(grace.Milliseconds(), 10)
	}
	cmd.Args = append([]string{executable, ownedSupervisorArg, lifeline, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = executable
	// No parent-death signal: it fires when the starting thread ends, not
	// only when the process does. The pipe follows the process.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	return func() {
		_ = writer.Close()
		_ = reader.Close()
		noteEnded(cmd)
	}, nil
}

// processEntry is one live process of the kernel's table. Zombies are left
// out: they hold no resources and cannot be stopped.
type processEntry struct {
	ref           Reference
	parent, group int
}

// ownedSet follows processes that were proven to belong to a worker. Once
// recorded, an identity stays known after its parent is gone, which is how a
// tool that left the worker's session is still found.
type ownedSet struct {
	known map[Reference]bool
	live  []processEntry
}

func newOwnedSet(refs ...Reference) *ownedSet {
	set := &ownedSet{known: map[Reference]bool{}}
	for _, ref := range refs {
		if ref.PID > 1 && ref.Start != "" {
			set.known[ref] = true
		}
	}
	return set
}

func (s *ownedSet) refresh() error {
	table, err := processTable()
	if err != nil {
		return err
	}
	s.update(table)
	return nil
}

// update keeps the known processes that still run and adds their descendants
// and the members of the groups they lead.
func (s *ownedSet) update(table []processEntry) {
	children := map[int][]processEntry{}
	groups := map[int][]processEntry{}
	var queue []processEntry
	for _, entry := range table {
		children[entry.parent] = append(children[entry.parent], entry)
		groups[entry.group] = append(groups[entry.group], entry)
		if s.known[entry.ref] {
			queue = append(queue, entry)
		}
	}
	leaders := map[int]bool{}
	for ref := range s.known {
		leaders[ref.PID] = true
	}
	s.live = nil
	self, seen := os.Getpid(), map[int]bool{}
	for len(queue) > 0 {
		entry := queue[0]
		queue = queue[1:]
		if seen[entry.ref.PID] || entry.ref.PID <= 1 || entry.ref.PID == self {
			continue
		}
		seen[entry.ref.PID] = true
		s.known[entry.ref] = true
		leaders[entry.ref.PID] = true
		s.live = append(s.live, entry)
		queue = append(queue, children[entry.ref.PID]...)
		// A group keeps its number while it has members. A verified member
		// therefore proves that the number was not reused, also after its
		// leader has exited.
		if leaders[entry.group] && entry.group != syscall.Getpgrp() {
			queue = append(queue, groups[entry.group]...)
		}
	}
}

func (s *ownedSet) running(ref Reference) bool {
	for _, entry := range s.live {
		if entry.ref == ref {
			return true
		}
	}
	return false
}

func (s *ownedSet) refs(except Reference) []Reference {
	var refs []Reference
	for _, entry := range s.live {
		if entry.ref != except {
			refs = append(refs, entry.ref)
		}
	}
	return refs
}

// force kills every live member, the supervisor last: while it runs, it can
// still collect what the others leave behind.
func (s *ownedSet) force(supervisor Reference) error {
	var failed error
	leaders, hit := map[int]bool{}, map[int]bool{}
	for ref := range s.known {
		leaders[ref.PID] = true
	}
	for _, entry := range s.live {
		if entry.ref == supervisor {
			continue
		}
		// The group first, so that a tool started since the listing goes too.
		if g := entry.group; g > 1 && g != supervisor.PID && g != syscall.Getpgrp() && leaders[g] && !hit[g] {
			if alive, err := RunningReference(entry.ref); err == nil && alive {
				if current, err := syscall.Getpgid(entry.ref.PID); err == nil && current == g {
					hit[g] = true
					_ = syscall.Kill(-g, syscall.SIGKILL)
				}
			}
		}
		failed = errors.Join(failed, signalReference(entry.ref, syscall.SIGKILL))
	}
	if s.running(supervisor) {
		failed = errors.Join(failed, signalReference(supervisor, syscall.SIGKILL))
	}
	return failed
}

// Descendants lists the live processes below root, however they changed their
// group or session, as long as the chain of parents is intact. It returns
// nothing when root has exited or its PID was reused. Record the result: on
// macOS a tool in its own session outlives a supervisor that was killed and
// can afterwards be found only by its identity.
func Descendants(root Reference) ([]Reference, error) {
	if root.PID <= 1 || root.Start == "" {
		return nil, errors.New("worker supervisor identity missing")
	}
	set := newOwnedSet(root)
	if err := set.refresh(); err != nil {
		return nil, err
	}
	return set.refs(root), nil
}

// StopOptions adjusts StopOwned.
type StopOptions struct {
	// Stdin is the caller's end of the worker's input. It is closed before
	// the supervisor is signalled.
	Stdin io.Closer
	// Known holds identities recorded earlier with Descendants. Those that
	// still run are stopped too, even if the supervisor is already gone.
	Known []Reference
	// Grace is how long the supervisor may take to finish; zero means 5 s.
	Grace time.Duration
}

// StopOwned stops a worker started through WrapOwned: it lists the worker's
// processes, closes its input, asks the supervisor to stop, waits, lists again
// and kills what is left. Only processes whose identity is verified are
// signalled; a reused PID never is. The caller still waits for the command.
//
// It returns the processes that could not be stopped, with an error.
func StopOwned(supervisor Reference, options StopOptions) ([]Reference, error) {
	if supervisor.PID <= 1 || supervisor.Start == "" {
		return nil, errors.New("worker supervisor identity missing")
	}
	set := newOwnedSet(append([]Reference{supervisor}, options.Known...)...)
	// A failed listing must not keep the supervisor from being stopped.
	_ = set.refresh()
	if options.Stdin != nil {
		_ = options.Stdin.Close()
	}
	// Without the signal, the forced stop below still ends the worker.
	termErr := signalReference(supervisor, syscall.SIGTERM)
	grace := options.Grace
	if grace <= 0 {
		grace = defaultStopGrace
	}
	var listErr error
	// Listing on every turn also records tools started during the shutdown,
	// while their parents can still be seen.
	for deadline := time.Now().Add(grace); ; time.Sleep(stopPoll) {
		listErr = set.refresh()
		if listErr == nil && !set.running(supervisor) || time.Now().After(deadline) {
			break
		}
	}
	var signalErr error
	for deadline := time.Now().Add(forceWait); ; time.Sleep(stopPoll) {
		if listErr == nil && len(set.live) == 0 {
			return nil, nil
		}
		if time.Now().After(deadline) {
			break
		}
		signalErr = set.force(supervisor)
		listErr = set.refresh()
	}
	left := set.refs(Reference{})
	return left, errors.Join(fmt.Errorf("%d worker processes did not stop", len(left)), listErr, termErr, signalErr)
}
