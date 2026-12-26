package terms

import (
	"cmp"
	"strings"
)

// Choice is who does the work. An empty Model or Effort is the engine's own default.
type Choice struct{ Engine, Model, Effort string }

// From is where a choice can come from beside the order itself.
type From struct {
	Conversation Choice // as it goes on now
	// Worker is the user's setting for workers: for an engine, or with "" the engine that
	// is chosen for all of them, which is empty for "the same as the conversation". It is
	// nil for work that is no worker's.
	Worker func(engine string) Choice
	Start  Choice // what a new conversation begins with
}

// Settle says who does the work. What the order names counts first, then the setting for
// workers, then the conversation. A model belongs to its engine and an effort to its
// model, so nothing of one engine is taken for another.
func Settle(ordered Choice, from From) Choice {
	worker := from.Worker
	if worker == nil {
		worker = func(string) Choice { return Choice{} }
	}
	base, usual := from.Conversation, worker("")
	switch {
	case usual.Engine != "" && (ordered.Engine == "" || ordered.Engine == usual.Engine):
		// An engine without a model says nothing of the model, and of the conversation's own
		// engine that is the one it goes on with.
		if usual.Model != "" || usual.Engine != base.Engine {
			base = usual
		}
	case ordered.Engine != "" && ordered.Engine != base.Engine:
		base = worker(ordered.Engine)
		if base.Model == "" && from.Start.Engine == ordered.Engine {
			base = from.Start
		}
		base.Engine = ordered.Engine
	}
	ordered.Engine = base.Engine
	if ordered.Model == "" || ordered.Model == base.Model {
		ordered.Model, ordered.Effort = base.Model, cmp.Or(ordered.Effort, base.Effort)
	}
	return ordered
}

// Who names who does the work, for the screen.
func Who(engine, model, effort, mode string) string {
	if effort != "" {
		effort += " effort"
	}
	all := []string{engine, cmp.Or(model, "its usual model"), effort, cmp.Or(mode, "with the permissions that Settings have for it")}
	var parts []string
	for _, one := range all {
		if one != "" {
			parts = append(parts, one)
		}
	}
	return strings.Join(parts, " · ")
}

// Order is a worker that is to be started.
type Order struct {
	Title, Do string
	Who       string
	Again     bool   // it goes on with work that is there
	Note      string // what is wanted of it then
	Reviewer  string // who reviews it by itself afterwards, or empty
	Merge     bool   // it is merged by itself afterwards
}

// mostDo is how much of a task is shown in the question, in letters.
const mostDo = 600

// Card is the question before a worker starts.
func Card(o Order) string {
	first := "Start a worker for this: " + o.Title
	if o.Again {
		first = "Let a worker go on with this: " + o.Title
	}
	lines := []string{first}
	if do := short(o.Do); do != "" && do != o.Title {
		lines = append(lines, do)
	}
	if note := short(o.Note); note != "" {
		lines = append(lines, "What is wanted now: "+note)
	}
	lines = append(lines, "Who does it: "+o.Who)
	switch {
	case o.Reviewer != "" && o.Merge:
		lines = append(lines, "Afterwards, without asking again: a review by "+o.Reviewer+", and when it finds nothing the work is merged into your branch.")
	case o.Merge:
		lines = append(lines, "Afterwards, without asking again: the work is merged into your branch.")
	case o.Reviewer != "":
		lines = append(lines, "Afterwards, without asking again: a review by "+o.Reviewer+". Your branch stays as it is until you accept the work.")
	default:
		lines = append(lines, "It works on a branch of its own. Yours stays as it is until you accept the work.")
	}
	for i, line := range lines { // a window can show them as one
		if !strings.ContainsRune(".!?…", []rune(line)[len([]rune(line))-1]) {
			lines[i] += "."
		}
	}
	return strings.Join(lines, "\n")
}

func short(text string) string {
	r := []rune(strings.TrimSpace(text))
	if len(r) > mostDo {
		return strings.TrimSpace(string(r[:mostDo])) + "…"
	}
	return string(r)
}
