package work

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// CheckOrder asks for one run of the project's tests.
type CheckOrder struct {
	Run     string // the work to test; empty: the user's branch, as it is committed
	Command string // empty: that of the rules, else the usual one for such a project
}

const checkKind = "work-check"

// Check runs the project's tests in a copy of its own, on the work of a run or on
// the user's branch, for example after a merge. What they print comes as text. The
// stream ends with Finished also when the tests fail; how they ended is in Run.Check
// or LastCheck. Nothing waits for it, and it holds nothing back.
func (h *Head) Check(ctx context.Context, o CheckOrder) <-chan Event {
	j, err := h.newCheck(ctx, o, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

// CheckCommand is the command that Check would run now, or empty when it knows none.
func (h *Head) CheckCommand() string {
	if command := h.testCommand(); command != "" {
		return command
	}
	return check.Guess(h.needs.Folder)
}

// TestCommands are the usual commands for the tests of what is found in the project's
// folder, the likeliest first, whatever the user has chosen. It may be empty.
func (h *Head) TestCommands() []string { return check.Found(h.needs.Folder) }

// LastCheck is the last run of the tests on the user's branch, or nil.
func (h *Head) LastCheck() (*Check, error) {
	var c Check
	found, err := h.loadJSON(checkKind, "project", &c)
	if err != nil {
		return nil, errors.New("The last run of the tests could not be read.")
	}
	if !found {
		return nil, nil
	}
	return &c, nil
}

func (h *Head) newCheck(ctx context.Context, o CheckOrder, chat bool) (*job, error) {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return nil, err
	}
	commit, title, from := place.Base, "Your branch "+place.Branch, []string{h.needs.Folder}
	if o.Run != "" {
		k, err := h.ended(o.Run)
		if err != nil {
			return nil, err
		}
		if commit, err = deliver.Tip(ctx, git.Run, k.Top, k.Branch); err != nil {
			return nil, err
		}
		place.Top, place.Sub, title = k.Top, k.Sub, k.Task.Title
		if k.Path != "" { // a worker may have needed something new
			from = append([]string{(workers.Folder{Path: k.Path}).In(k.Sub)}, from...)
		}
	}
	return h.begin(ctx, about{what: "check", run: o.Run, title: title, chat: chat}, func(ctx context.Context, j *job) Event {
		c, last := h.check(ctx, j, place, commit, o.Command, from)
		if last.Kind == Failed || last.Stopped {
			return last
		}
		err := error(nil)
		if o.Run != "" {
			err = h.change(o.Run, func(k *kept) { k.Check = &c })
		} else if h.saveJSON(checkKind, "project", c) != nil {
			err = errors.New("How the tests ended could not be saved.")
		}
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		return last
	})
}

func (h *Head) check(ctx context.Context, j *job, place workers.Place, commit, command string, from []string) (Check, Event) {
	whole := context.WithoutCancel(ctx)
	h.folders.Lock()
	folder, err := h.workers.Show(whole, place, j.id, commit)
	h.folders.Unlock()
	defer func() {
		h.folders.Lock()
		defer h.folders.Unlock()
		if folder.Path != "" {
			h.workers.Drop(whole, place.Top, folder.Path)
		}
	}()
	if err != nil {
		return Check{}, Event{Kind: Failed, Text: err.Error()}
	}
	if command == "" {
		command = h.testCommand()
	}
	if command == "" {
		command = check.Guess(folder.Work)
	}
	c := Check{Command: command, At: time.Now()}
	if command == "" {
		c.State, c.Why = CheckNotRun, "Marshal does not know how the tests of this project are run. Set the command in the settings."
		return c, Event{Kind: Finished, Text: c.Why}
	}
	if borrowed := check.Borrow(folder.Work, from...); len(borrowed) > 0 {
		j.step("borrowed", "Uses what is installed already: "+strings.Join(borrowed, ", "), ActivityDone)
	}

	limit := h.rules().Minutes
	running, cancel := context.WithCancel(ctx)
	if limit > 0 {
		running, cancel = context.WithTimeout(ctx, time.Duration(limit)*minute)
	}
	defer cancel()
	j.step("tests", command, ActivityStarted)
	out := &printed{tell: func(text string) { j.tell(Event{Kind: TextPiece, Text: text}) }}
	h.awake.Works(j.id, true)
	code := h.runTests(running, folder.Work, command, out)
	h.awake.Works(j.id, false)
	c.Took, c.Output = time.Since(c.At), out.end()
	switch {
	case ctx.Err() != nil:
		j.step("tests", command, ActivityFailed)
		return c, Event{Kind: Finished, Stopped: true}
	case running.Err() != nil:
		c.State, c.Why = CheckNotRun, "The tests took longer than you let one work, so they were ended before they were through."
	case code < 0:
		c.State, c.Why = CheckNotRun, "The tests could not be started, or were ended from outside."
	default:
		state, why := check.Judge(code, c.Output)
		c.State, c.Why = CheckState(state), why
	}
	state := ActivityDone
	if c.State != CheckPassed {
		state = ActivityFailed
	}
	j.step("tests", command, state)
	return c, Event{Kind: Finished, Text: c.Why, Facts: Facts{Duration: c.Took}}
}

// printed passes on what a program prints, and keeps the end of it.
type printed struct {
	mu   sync.Mutex
	last []byte
	sent int
	tell func(string)
}

const (
	mostKept = 32 << 10 // of the end
	mostSent = 1 << 20  // into the stream
)

func (p *printed) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = append(p.last, data...)
	if over := len(p.last) - mostKept; over > mostKept {
		p.last = append([]byte{}, p.last[over:]...)
	}
	if p.sent < mostSent {
		p.sent += len(data)
		text := strings.ToValidUTF8(string(data), "")
		if p.sent >= mostSent {
			text += "\n(More is not shown here.)\n"
		}
		p.tell(text)
	}
	return len(data), nil
}

func (p *printed) end() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.ToValidUTF8(string(p.last[max(0, len(p.last)-mostKept):]), "")
}
