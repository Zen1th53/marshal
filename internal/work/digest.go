package work

import (
	"fmt"
	"slices"
	"strings"
)

// mostRuns is how many pieces of work a digest, or one page, tells of.
const mostRuns = 15

// Digest tells an engine in plain text how the work is: the tasks, what runs, what
// waits for the user and what was found. It has ids in it, so it is not for a screen.
// It is made of SavedRuns and does not wait for git.
func (h *Head) Digest() (string, error) { return h.digest(false) }

func (h *Head) digest(look bool) (string, error) {
	tasks, err := h.toldTasks()
	if err != nil {
		return "", err
	}
	runs, err := h.toldRuns(look)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	if len(tasks) == 0 {
		say("The task list is empty.")
	} else {
		say("The task list:")
	}
	for _, t := range tasks { // all, because the open ones are mostly the last
		b.WriteString(taskText(t, runs))
	}
	if len(runs) == 0 {
		say("No worker has been started yet.")
	} else {
		say("\nThe work, the newest first:")
	}
	for i, r := range runs {
		if i >= mostRuns && r.State != Running {
			say("(%d older ones are left out. %s)", len(runs)-i, nextPage(onlyWork, runs[i-1].ID))
			break
		}
		b.WriteString(runText(r))
	}
	for _, j := range h.toldJobs(runs) {
		if j.What == "plan" || j.What == "design" || j.What == "check" || j.What == "review" && j.Run == "" {
			say("Also runs now: %s, %s", j.What, j.Title)
		}
		if j.unborn {
			say("Ordered already, but its place is not settled, so do not order it again: %s (id %s)", j.Title, j.ID)
		}
		if j.Question != nil && (j.What != "build" || j.unborn) {
			say("  the %s asks the user, who answers with a click; you cannot, so tell the user and do not wait: %s", j.What, oneLine(j.Question.Text, 300))
		}
	}
	if own, err := h.ReviewsOfChanges(); err == nil && len(own) > 0 {
		for i := range own {
			own[i].Review = *h.toldReview(&own[i].Review, own[i].Review.At)
			if !h.mayTell(own[i].Review.At, own[i].Source.Title) {
				own[i].Source.Title = "Earlier changes"
			}
		}
		say("\nReviews of the user's own changes, the newest first:")
		for _, one := range own[:min(3, len(own))] {
			say("- %s, %s, by %s, found: %d", one.Source.Title, clock(one.Review.At), one.Review.Engine, len(one.Review.Findings))
			for _, f := range one.Review.Findings[:min(10, len(one.Review.Findings))] {
				say("    %s %s: %s", f.Serious, f.Place, oneLine(f.Wrong, 300))
			}
		}
	}
	if g, err := h.Goal(); err == nil {
		g.Review = h.toldReview(g.Review, g.ReviewSaid)
		if !h.mayTell(g.DesignSaid, g.Design) {
			say("\nThere is a design. %s", leftOut)
		} else if g.Design != "" {
			say("\nThere is a design:\n%s", oneLine(g.Design, 1500))
		}
		if g.Review != nil {
			for i, f := range g.Review.Findings { // the place is the name of a task here
				if !h.mayTell(g.ReviewSaid, f.Place) {
					g.Review.Findings[i].Place = ""
				}
			}
			say("\nFresh eyes on the plan found: %d", len(g.Review.Findings))
			for _, f := range g.Review.Findings {
				say("  %s %s: %s", f.Serious, f.Place, oneLine(f.Wrong, 300))
			}
		}
	}
	return b.String(), nil
}

var taskWords = map[TaskState]string{TaskOpen: "open", TaskRunning: "a worker is at it", TaskWaits: "built, waits for the user's word", TaskDone: "accepted"}

func taskText(t Planned, runs []Run) string {
	var b strings.Builder
	how := taskWords[t.State]
	if t.State == TaskRunning {
		if i := slices.IndexFunc(runs, func(r Run) bool { return r.ID == t.Run }); i >= 0 {
			switch r := runs[i]; {
			case r.Asks:
				how = "a worker waits for the user to press Start"
			case r.Waits != "":
				how = r.Waits
			}
		}
	}
	fmt.Fprintf(&b, "- task %s: %s (%s)\n", t.Task.ID, t.Task.Title, how)
	if t.Task.Head != "" {
		fmt.Fprintf(&b, "  head: %s\n", t.Task.Head)
	}
	if t.Claimed && t.State == TaskOpen {
		b.WriteString("  claimed: release it before sending it to a checked worker\n")
	}
	if len(t.After) > 0 && t.State != TaskDone {
		fmt.Fprintf(&b, "  waits for: %s\n", strings.Join(t.After, ", "))
	}
	if len(t.Shares) > 0 {
		fmt.Fprintf(&b, "  touches the same files as: %s\n", strings.Join(t.Shares, ", "))
	}
	return b.String()
}

func runText(r Run) string {
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	say("- run %s: %s: %s", r.ID, oneLine(r.Task.Title, 120), stateWords(r))
	if r.Engine != "" {
		say("  by %s", strings.TrimSpace(r.Engine+" "+r.Model))
	}
	if r.Branch != "" && r.State != Running {
		say("  changed %d files, +%d -%d", r.Files, r.Added, r.Removed)
	}
	for _, one := range []struct{ what, text string }{
		{"why", r.Why}, {"waits", r.Waits}, {"what followed", r.Follow}, {"no review", r.ReviewWhy},
		{"the merge was refused for", strings.Join(r.Conflict, ", ")}, {"went on in run", r.Next},
	} {
		if one.text != "" {
			say("  %s: %s", one.what, one.text)
		}
	}
	if r.Question != nil {
		say("  asks the user, who answers with a click: %s", oneLine(r.Question.Text, 300))
	}
	if r.Reviewing {
		say("  is being reviewed")
	}
	if v := r.Review; v != nil && r.State != RunAccepted {
		say("  the review by %s found: %d", v.Engine, len(v.Findings))
		for n, f := range v.Findings {
			if n == 10 {
				say("    (more are left out)")
				break
			}
			say("    %s %s: %s", f.Serious, f.Place, oneLine(f.Wrong, 300))
		}
	}
	if c := r.Check; c != nil {
		say("  the tests: %s. %s", c.State, c.Why)
	}
	if r.Report != "" && r.State != RunAccepted && r.Newer == "" {
		say("  it wrote: %s", oneLine(r.Report, 600))
	}
	if r.leftOut {
		say("  %s", leftOut)
	}
	return b.String()
}

func stateWords(r Run) string {
	if r.Newer != "" {
		return "an earlier version; its work is in run " + r.Newer
	}
	if r.connecting {
		return "Marshal is connecting the branch"
	}
	if c := r.Repair; c != nil {
		return "has tree rule violations. Choose " + c.Accept + ", " + c.Fix + " or " + c.Decline + " in Tasks."
	}
	if c := r.Connection; c != nil {
		return "waits for the user to choose " + c.Connect + " or " + c.Separate
	}
	switch r.State {
	case Running:
		if r.Asks {
			return "waits for the user to press Start"
		}
		if r.Paused {
			return "paused by the user"
		}
		if r.Waits != "" {
			return "has not started yet"
		}
		if r.Silent {
			return "runs, but nothing was heard from it for a while"
		}
		return "runs"
	case RunFinished:
		if r.Empty {
			return "finished and changed nothing"
		}
		return "finished, waits for the user's word"
	case RunStopped:
		if r.Empty || r.Branch == "" {
			return "stopped before it changed anything"
		}
		return "stopped, its work is kept"
	case RunFailed:
		if r.Empty {
			return "failed and changed nothing"
		}
		return "failed, its work is kept"
	case RunAccepted:
		return "accepted into " + r.Into
	case RunDeclined:
		return "declined"
	}
	return string(r.State)
}
