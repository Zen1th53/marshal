package work

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/events"
	"github.com/Zen1th53/marshal/internal/work/pages"
)

// What follows tells the engine of the chat single things, as Digest tells it all. It
// has ids in it, so it is not for a screen.

// waiting is what waits for the user, or for the user's word to go on.
func (h *Head) waiting() (string, error) {
	runs, err := h.toldRuns(false)
	if err != nil {
		return "", err
	}
	var all []string
	title := "This waits for the user:"
	for _, j := range h.toldJobs(runs) {
		if j.Question != nil {
			all = append(all, fmt.Sprintf("the %s “%s” (%s) asks, and the user answers with a click: %s", j.What, j.Title, cmp.Or(j.Run, j.ID), oneLine(j.Question.Text, 300)))
		}
		if j.Paused {
			all = append(all, fmt.Sprintf("the worker on “%s” (run %s) is paused by the user", j.Title, j.Run))
		}
	}
	for _, r := range runs {
		if !waitsForWord(r) && r.Wants != WantsCut || r.State == RunFinished && r.Empty {
			continue
		}
		if r.connecting {
			title = "Pending work and connections in progress:"
		}
		line := fmt.Sprintf("“%s” (run %s): %s", r.Task.Title, r.ID, stateWords(r))
		switch {
		case r.Wants == WantsAccount:
			line += "; the chosen account is gone and another is needed"
		case r.Wants == WantsLimit:
			line += "; its worker met a usage limit, and nobody has gone on with it yet: " + r.Why
		case r.Wants == WantsCut:
			line += "; Marshal was closed before it was done, and nobody has gone on with it yet"
		case r.Reviewing:
			line += "; it is being reviewed now"
		case len(r.Conflict) > 0:
			line += "; its merge was refused for " + strings.Join(r.Conflict, ", ")
		case r.Review != nil:
			line += fmt.Sprintf("; the review found %d", len(r.Review.Findings))
		case r.ReviewWhy != "":
			line += "; it has no review: " + r.ReviewWhy
		}
		all = append(all, line)
	}
	if len(all) == 0 {
		return "Nothing waits for the user.", nil
	}
	return title + "\n- " + strings.Join(all, "\n- "), nil
}

// The lists that can be read page by page, by their names for the engine.
const (
	onlyTasks  = "tasks"
	onlyWork   = "work"
	onlyEvents = "events"
)

// nextPage tells the engine how to get what comes after the entry with this key.
func nextPage(only, key string) string {
	return fmt.Sprintf("The next page: only “%s”, after “%s”.", only, key)
}

// page is one page of a whole list, after the entry with the key last.
func page(only, last string, all []pages.Entry, most int) (string, error) {
	text, next, left, found := pages.After(all, last, most)
	switch {
	case !found:
		return "", errors.New("The entry that this page comes after is not in the list any more. Ask again without after.")
	case text == "":
		return "Nothing comes after this.", nil
	case next != "":
		text += fmt.Sprintf("(%d more. %s)\n", left, nextPage(only, next))
	}
	return text, nil
}

// mostTasks is how many tasks are on one page.
const mostTasks = 50

func (h *Head) taskPage(last string) (string, error) {
	tasks, err := h.toldTasks()
	if err != nil {
		return "", err
	}
	runs, err := h.toldRuns(false)
	if err != nil {
		return "", err
	}
	if len(tasks) == 0 {
		return "The task list is empty.", nil
	}
	var all []pages.Entry
	for _, t := range tasks {
		all = append(all, pages.Entry{Key: t.Task.ID, Text: taskText(t, runs)})
	}
	return page(onlyTasks, last, all, mostTasks)
}

func (h *Head) workPage(last string) (string, error) {
	runs, err := h.toldRuns(true)
	if err != nil {
		return "", err
	}
	if len(runs) == 0 {
		return "No worker has been started yet.", nil
	}
	var all []pages.Entry
	for _, r := range runs {
		all = append(all, pages.Entry{Key: r.ID, Text: runText(r)})
	}
	return page(onlyWork, last, all, mostRuns)
}

// mostEvents is how many things that happened are on one page.
const mostEvents = 40

// eventPage has the last things that happened, the newest first.
func (h *Head) eventPage(last string) (string, error) {
	runs, err := h.toldRuns(false)
	if err != nil {
		return "", err
	}
	events, err := h.toldEvents(runs)
	if err != nil {
		return "", err
	}
	if len(events) == 0 {
		return "Nothing has happened yet.", nil
	}
	var all []pages.Entry
	for _, e := range slices.Backward(events) {
		text := fmt.Sprintf("- %s: %s “%s” %s", clock(e.At), e.What, e.Title, oneLine(e.Text, 300))
		if e.Run != "" {
			text += " (run " + e.Run + ")"
		}
		all = append(all, pages.Entry{Key: strconv.FormatInt(e.At.UnixNano(), 36), Text: text + "\n"})
	}
	text, err := page(onlyEvents, last, all, mostEvents)
	if err == nil && last == "" {
		text = "What happened, the newest first:\n" + text
	}
	return text, err
}

func clock(at time.Time) string { return at.Local().Format("2 January 15:04") }

// hands are the engines that can be ordered, and who works now.
func (h *Head) hands() string {
	var b strings.Builder
	names := map[string]string{}
	if h.needs.Engines != nil {
		b.WriteString("Engines that can be ordered:\n")
		for _, e := range h.needs.Engines() {
			names[e.ID] = e.Name
			fmt.Fprintf(&b, "- %s: %s\n", e.ID, e.Name)
		}
	}
	runs, err := h.toldRuns(false)
	if err != nil {
		b.WriteString(err.Error() + "\n")
		return b.String()
	}
	jobs := h.toldJobs(runs)
	if len(jobs) == 0 {
		b.WriteString("Nobody works now.\n")
		return b.String()
	}
	b.WriteString("Current orders:\n")
	for _, j := range jobs {
		who := cmp.Or(names[j.With.Engine], j.With.Engine, "nobody chosen yet")
		if j.What == "check" {
			who = "the project's tests"
		}
		fmt.Fprintf(&b, "- %s: %s “%s”, since %s", strings.TrimSpace(who+" "+j.With.Model+" "+j.With.Effort), j.What, j.Title, clock(j.Started))
		if j.Paused {
			b.WriteString(", paused")
		} else if j.Asks {
			b.WriteString(", has not started. The card offers Start and Not now.")
		} else if j.Waits != "" {
			b.WriteString(", waiting. " + j.Waits)
		} else if j.Question != nil {
			b.WriteString(", waiting for an answer")
		} else {
			b.WriteString(", running")
		}
		fmt.Fprintf(&b, " (id %s)\n", j.ID)
	}
	return b.String()
}

// receipt says what became of one order, also of one that has left nothing else.
func (h *Head) receipt(id string) (string, error) {
	runs, err := h.toldRuns(true)
	if err != nil {
		return "", err
	}
	all, err := h.toldEvents(runs)
	if err != nil {
		return "", err
	}
	own := events.Of(all, id)
	at := slices.IndexFunc(runs, func(r Run) bool { return r.ID == id })
	j := h.job(id)
	if len(own) == 0 && at < 0 && j == nil {
		return "", errors.New("There is no order with this id, or it is too long ago.")
	}
	var b strings.Builder
	for _, e := range own {
		fmt.Fprintf(&b, "%s: the %s “%s” %s\n", clock(e.At), e.What, e.Title, e.Text)
	}
	runsNow := slices.ContainsFunc(h.running(), func(one *job) bool { return one.id == id })
	switch {
	case runsNow && j != nil && j.isPaused():
		b.WriteString("It is paused by the user.\n")
	case runsNow && (len(own) == 0 || begunOnly(own)):
		b.WriteString("It has not ended yet.\n")
	case len(own) > 0 && begunOnly(own):
		b.WriteString("Marshal was closed before it came to its end.\n")
	}
	if at >= 0 {
		r := runs[at]
		fmt.Fprintf(&b, "The work: %s\n", stateWords(r))
		for _, more := range []string{r.Waits, r.Why, r.Unclear, r.Follow} {
			if more != "" {
				b.WriteString(more + "\n")
			}
		}
	}
	return b.String(), nil
}

// begunOnly reports whether an order has no end among what happened with it.
func begunOnly(own []events.Entry) bool {
	last := own[len(own)-1].Text
	return last == "started" || last == asksWords
}

// result is all that a piece of work has left: its report, what was found, how the tests
// ended, and where it is.
func result(r Run) string {
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	say("“%s”: %s", r.Task.Title, stateWords(r))
	if r.leftOut {
		say("%s", leftOut)
	}
	if r.Branch != "" && r.leftOut { // its name has words of the order
		say("Its last commit: %s, %d files changed, +%d -%d", cmp.Or(r.Commit, "none"), r.Files, r.Added, r.Removed)
	} else if r.Branch != "" {
		say("Its branch: %s, last commit %s, %d files changed, +%d -%d", r.Branch, cmp.Or(r.Commit, "none"), r.Files, r.Added, r.Removed)
	}
	if r.Why != "" {
		say("%s", r.Why)
	}
	if len(r.Breaks) > 0 {
		say("%s", r.Breaks.Error())
	}
	if r.Unclear != "" {
		say("%s", r.Unclear)
	}
	if r.Report != "" {
		say("\nWhat the worker wrote:\n%s", r.Report)
	}
	if r.Review != nil {
		say("\nThe review by %s, %s, found %d:", r.Review.Engine, clock(r.Review.At), len(r.Review.Findings))
		for _, f := range r.Review.Findings {
			say("- %s %s: %s", f.Serious, f.Place, f.Wrong)
		}
	} else {
		say("\nIt has no review. %s", r.ReviewWhy)
	}
	if c := r.Check; c != nil {
		say("\nThe tests, %s, with %s: %s. %s\n%s", clock(c.At), c.Command, c.State, c.Why, c.Output)
	}
	return b.String()
}
