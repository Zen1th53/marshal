package tui

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// heldTally counts the tasks a change affects by what they are doing, so the
// card never calls merged or finished work "running".
type heldTally struct {
	notStarted, running, review, accepted, merged, stopped, cancelled int
}

// add counts one task. launching marks a launch dispatch has already claimed.
func (t *heldTally) add(state marshal.TaskState, launching bool) {
	switch {
	case launching || state == marshal.Dispatched:
		t.running++
	case taskNotStarted(state):
		t.notStarted++
	case state == marshal.HandedIn:
		t.review++
	case state == marshal.Accepted:
		t.accepted++
	case state == marshal.Merged:
		t.merged++
	case state == marshal.Cancelled:
		t.cancelled++
	default:
		t.stopped++
	}
}

func (t heldTally) total() int {
	return t.notStarted + t.running + t.review + t.accepted + t.merged + t.stopped + t.cancelled
}

// tally is what the change's tasks are doing now: from the run on the panel
// when it is the card's run, else as counted when the hold applied.
func (c changeCard) tally(run *marshal.Run) heldTally {
	now := heldTally{notStarted: c.notStarted, running: c.running}
	if c.counted.total() > 0 {
		now = c.counted
	}
	if run == nil || len(c.ids) == 0 {
		return now
	}
	var live heldTally
	for _, id := range c.ids {
		if task, ok := runTask(*run, id); ok {
			live.add(task.State, false)
		}
	}
	if live.total() != len(c.ids) {
		return now
	}
	return live
}

// changeHoldHeadline is the card's first line: how many tasks the hold paused
// and where the other affected tasks are. The runtime writes it from the
// counts it verified, never the model.
func changeHoldHeadline(t heldTally) string {
	t = heldTally{notStarted: t.notStarted, running: t.total() - t.notStarted}
	total := t.total()
	if t.notStarted == 0 {
		tasks, it, will := "tasks are", "they", "them"
		if total == 1 {
			tasks, it, will = "task is", "it", "it"
		}
		switch total {
		case 0:
			return "No task of the run is affected."
		case t.running:
			return "The affected " + tasks + " already running; " + it + " will finish first."
		case t.review:
			return "The affected " + tasks + " already built and in review."
		case t.accepted:
			return "The affected " + tasks + " already accepted and will be merged."
		case t.merged:
			return "The affected " + tasks + " already merged. The change is built on top of " + will + "."
		case t.stopped:
			return "The affected " + tasks + " stopped and not running."
		case t.cancelled:
			return "The affected " + tasks + " cancelled."
		}
	}
	var parts []string
	if t.notStarted > 0 {
		parts = append(parts, fmt.Sprintf("I paused %d affected %s.", t.notStarted, changePlural(t.notStarted, "task", "tasks")))
	}
	for _, p := range []struct {
		n    int
		what string
	}{
		{t.running, "already running and will finish first."},
		{t.review, "in review."},
		{t.accepted, "accepted and will be merged."},
		{t.merged, "already merged; the change is built on top."},
		{t.stopped, "stopped and not running."},
		{t.cancelled, "cancelled."},
	} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s %s", p.n, changeIsAre(p.n), p.what))
		}
	}
	return strings.Join(parts, " ")
}

// changeChoiceLine says what the card's two keys do.
func changeChoiceLine(t heldTally) string {
	line := "Apply tells the Marshal to amend the plan for your change; keep "
	if t.notStarted > 0 {
		return line + "releases the paused tasks and the run goes on as planned."
	}
	return line + "leaves the run as it is."
}

// holdAppliedNotice is the Marshal's inbox receipt for an applied hold.
func holdAppliedNotice(ids []string, t heldTally, pin bool) string {
	text := "Held: " + strings.Join(ids, ", ") + ". "
	if t.notStarted > 0 {
		text += fmt.Sprintf("%d not started and will not be dispatched while held. ", t.notStarted)
	}
	if t.running > 0 {
		text += fmt.Sprintf("%d already running; a hold does not stop it. ", t.running)
	}
	if built := t.review + t.accepted; built > 0 {
		text += fmt.Sprintf("%d already built; a hold does not stop its review or merge. ", built)
	}
	if t.merged > 0 {
		text += fmt.Sprintf("%d already merged; keep it in the amended plan, the same run continues on its merged work. ", t.merged)
	}
	if t.stopped > 0 {
		text += fmt.Sprintf("%d stopped. ", t.stopped)
	}
	if t.cancelled > 0 {
		text += fmt.Sprintf("%d cancelled. ", t.cancelled)
	}
	if pin {
		return text + "This is the owner's hold: it stays until a release proposal or the owner's [x] release on the Board; no change answer and no amendment releases it."
	}
	return text + "The Board asks the owner: [Enter] apply this change or [k] keep the current goal. For a hold with no goal change, send the hold with \"until\":\"release\"."
}

func changePlural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func changeIsAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}
