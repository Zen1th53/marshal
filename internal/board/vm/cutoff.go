package vm

import (
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// CutOffNote is the task row's short state for a build that was cut off.
const CutOffNote = "interrupted"

// StoppedNote is the same for a build that the owner stopped.
const StoppedNote = "stopped by you"

// CutOff is a Manual build whose Marshal ended before the build did: the
// program was killed, closed or replaced by a newer version. Or the owner
// stopped it. Every surface
// takes its words from here.
type CutOff struct {
	// Kept is the checkout of the cut-off build, "" when none was kept.
	Kept string
	// Unsure is set while Marshal cannot tell whether the worker ended.
	Unsure bool
	// Stopped is set when the owner stopped the build.
	Stopped bool
	// Finished is set when the worker had ended before Marshal did. Reply is
	// the last it said, which nobody checked.
	Finished bool
	Reply    string
}

// CutOffBuild reads whether task's newest build was cut off from the saved
// attempts, newest first. root shortens the kept path. It is nil once a newer
// build was ordered or the task moved on.
func CutOffBuild(task marshal.Task, attempts []marshal.ManualAttempt, root string) *CutOff {
	a := marshal.InterruptedBuild(task, attempts)
	if a == nil {
		return nil
	}
	c := CutOffAttempt(*a, root)
	c.Unsure = task.State == marshal.Dispatched
	return &c
}

// CutOffAttempt is what a itself says about its end.
func CutOffAttempt(a marshal.ManualAttempt, root string) CutOff {
	kept := a.KeptCheckout()
	if rel, err := filepath.Rel(root, kept); kept != "" && root != "" && err == nil && filepath.IsLocal(rel) {
		kept = rel
	}
	c := CutOff{Kept: kept, Stopped: a.Outcome == marshal.ManualStopped}
	c.Reply, c.Finished = a.KeptReply()
	return c
}

// Ask is what the owner reads on the line that waits for them.
func (c CutOff) Ask(task string) string {
	if c.Stopped {
		return "you stopped the build of " + task + ": build it again"
	}
	return strings.TrimSpace(task + " build was interrupted: build it again")
}

// Stop is why an Auto run stands still: it goes on as a whole.
func (c CutOff) Stop(task string) string {
	return strings.TrimSpace(task + " build was interrupted and nothing is working on it.")
}

// rowReplyMax is how much of a last reply the task row shows, in characters.
const rowReplyMax = 80

// Label is the task row's reason, with where to look at what is left.
func (c CutOff) Label() string {
	label := "the build was interrupted: build it again"
	if c.Stopped {
		label = "you stopped the build: build it again"
	}
	if c.Unsure && c.Stopped {
		label = "you stopped the build; Marshal cannot tell whether its worker ended"
	} else if c.Unsure {
		label = "the build was interrupted; Marshal cannot tell whether its worker ended"
	}
	if words := []rune(c.Reply); len(words) > rowReplyMax {
		// The card and Activity have all of it.
		c.Reply = strings.TrimSpace(string(words[:rowReplyMax])) + "…"
	}
	for _, line := range c.Lines() {
		label += " · " + line
	}
	return label
}

// Note is the task row's short state.
func (c CutOff) Note() string {
	if c.Stopped {
		return StoppedNote
	}
	return CutOffNote
}

// Lines say what is left of the build.
func (c CutOff) Lines() (lines []string) {
	for _, line := range []string{c.ReplyLine(), c.KeptLine()} {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// ReplyLine is what a worker said that had ended before Marshal did.
func (c CutOff) ReplyLine() string {
	switch {
	case !c.Finished:
		return ""
	case c.Reply == "":
		return "its worker had finished without a last reply; the result is not checked"
	}
	return "its worker had finished; its last reply, not checked: " + c.Reply
}

// KeptLine names the kept checkout, "" for none.
func (c CutOff) KeptLine() string {
	if c.Kept == "" {
		return ""
	}
	return "its files are kept in " + c.Kept
}
