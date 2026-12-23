// Package legacycentre recognises a Marshal of an earlier version (0.9.2 to
// 1.0.x) that still works in a project. Those versions ran inside a terminal
// multiplexer; this package reads only the records they left in the project
// and asks the kernel about the processes named there. It never runs the
// multiplexer, and never types into, adopts or closes a pane.
package legacycentre

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// State is what is left of an earlier Marshal in a project.
type State int

const (
	// Gone: no earlier Marshal and none of its programs were found.
	Gone State = iota
	// Leftover: the earlier Marshal has ended, but programs it started may
	// still run. They are in Processes.
	Leftover
	// Running: the earlier Marshal itself is running, proven by its process
	// number and start time.
	Running
	// Held: some process holds the project and no record of an earlier
	// Marshal explains it. It may be a current background Marshal; ask that
	// first.
	Held
)

// Kind is what an earlier Marshal used a process for.
type Kind int

const (
	// Program was started by the Board; its purpose was not recorded. It can
	// be a conversation.
	Program Kind = iota
	// Chat is the conversation with the Marshal.
	Chat
	// Worker works on a task.
	Worker
)

// Process is a process an earlier Marshal started that may still run.
type Process struct {
	PID            int
	Kind           Kind
	Provider, Task string // when recorded
	// Proven is true when the start time matches the record. Without it the
	// number may have gone to another program: tell the owner, do not act.
	Proven bool
}

// Centre is the answer for one project at one moment.
type Centre struct {
	State     State
	Root      string // without symbolic links, as the records name it
	Board     processgroup.Reference
	Processes []Process
}

// stopWait is how long the earlier Marshal gets to end. It allows itself 15
// seconds to stop its chat and its workers in order.
var stopWait = 30 * time.Second

// settleWait is how long programs of an ended Marshal get to follow it.
var settleWait = 2 * time.Second

// Detect looks for an earlier Marshal in root. It changes nothing. Call it
// only when no current background Marshal answers for the project, and not
// from a process that holds the project itself.
func Detect(root string) (Centre, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Centre{}, err
	}
	if real, err = filepath.Abs(real); err != nil {
		return Centre{}, err
	}
	centre := Centre{Root: real}
	// An aliased state folder may belong to another project.
	if err := statepath.CheckPath(real, statepath.Path(real, "runtime")); err != nil {
		return centre, err
	}
	// Asked before the records: a Marshal that ends in between is then
	// reported as holding the project, never as gone.
	held, err := projectHeld(real)
	if err != nil {
		return centre, err
	}
	id, _ := readInstance(real)
	if id != "" {
		if owner, err := readLaunch(real, id, "owner"); err == nil {
			if ref, alive := owner.running(); alive {
				centre.State, centre.Board = Running, ref
			}
		}
	}
	centre.Processes = leftovers(real, id, centre.Board.PID)
	switch {
	case centre.State == Running:
	case held:
		centre.State = Held
	case len(centre.Processes) > 0:
		// A free lock does not prove that nothing runs: a chat can outlive
		// its Board.
		centre.State = Leftover
	}
	return centre, nil
}

// projectHeld asks the kernel whether a process holds the project. The probe
// is shared, does not wait and is let go at once.
func projectHeld(root string) (bool, error) {
	path := statepath.Path(root, "runtime-owner.lock")
	if err := statepath.CheckPath(root, path); err != nil {
		return false, err
	}
	file, err := os.OpenFile(path, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return true, nil
	}
	return false, err
}

// ConversationMayRun says whether a program that can hold the Marshal's
// conversation may still run. Then the saved conversation must not be
// continued: two programs in one conversation would damage it.
func (c Centre) ConversationMayRun() bool {
	for _, process := range c.Processes {
		if process.Kind != Worker {
			return true
		}
	}
	return false
}

// AttachCommands returns the exact commands that open the earlier session. A
// plain attach does not find it, because it runs on a server of Marshal's
// own. More than one means that several such servers run; the session is on
// one of them. None means that no server answers.
func (c Centre) AttachCommands() []string {
	var commands []string
	for _, socket := range liveSockets() {
		// The quotes matter: some shells give a leading "=" a meaning.
		commands = append(commands, "tmux -S "+shellQuote(socket)+" attach -t "+shellQuote("="+sessionName(c.Root)))
	}
	return commands
}

// Stop asks the earlier Marshal to end, as closing its terminal does, and
// waits until it has. Call it only after the owner confirmed. It signals the
// proven Board process alone, never by force: the Board ends its own chat and
// workers. Afterwards Detect tells whether something was left.
func (c Centre) Stop(ctx context.Context) error {
	if c.State != Running {
		return errors.New("no running earlier Marshal was identified")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(stopWait)
	// StopReference signals once and waits a few seconds; an error then only
	// means that the orderly end takes longer, which the loop settles.
	stopErr := processgroup.StopReference(c.Board)
	for {
		alive, err := processgroup.RunningReference(c.Board)
		if err == nil && !alive {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the earlier Marshal (process %d) is still running: %w", c.Board.PID, errors.Join(stopErr, err))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	// The pane of a chat closes a moment after the Board.
	for end := time.Now().Add(settleWait); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if now, err := Detect(c.Root); err != nil || now.State != Leftover || ctx.Err() != nil {
			break
		}
	}
	return nil
}
