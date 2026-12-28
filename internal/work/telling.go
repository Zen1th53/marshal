package work

import (
	"cmp"
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/events"
	"github.com/Zen1th53/marshal/internal/work/tools"
)

// What the user has forgotten may stand in the words of older work: in its order, its
// report, a review, or a failure. This file leaves such words out of everything that an
// engine is told. The user still sees them all, and state, figures and files stay.

const (
	earlierWork    = "earlier work"
	leftOutFinding = "The words of this finding are left out. Look at this place again."
	leftOut        = "Its words are left out, because the user has since forgotten something."
	orderLeftOut   = "The words of the earlier order are left out, because the user has since forgotten something. Learn from the changes in this branch and from the code what the work is. Do not guess the missing words, and say at the end what you could not tell."
	orderTooOld    = "This was ordered before you forgot a memory, so its words are not told to an engine. Order the work again in your own words, as a new task."
	planTooOld     = "Some open tasks were written before you forgot a memory, so their words are not told to an engine. Add them again as new tasks in your own words, take the old ones out of the list, and try once more."
	workerNotTold  = "The worker is not told the earlier order and report, because you have forgotten a memory since. It has the changes made until now."
	reviewNotTold  = "The reviewer is not told the order, because you have forgotten a memory since. It looks at the changes."
)

// mayTell reports whether an engine may be told these words. said is when the oldest of
// them was written, zero when that is not known.
func (h *Head) mayTell(said time.Time, texts ...string) bool {
	texts = slices.DeleteFunc(slices.Clone(texts), func(t string) bool { return strings.TrimSpace(t) == "" })
	return len(texts) == 0 || h.needs.MayTell == nil || h.needs.MayTell(said, texts...)
}

func (h *Head) mayTellTask(t Task, said time.Time) bool {
	return h.mayTell(said, t.Title, t.Do, t.Done)
}

// toldReview keeps where something was found and how serious it is.
func (h *Head) toldReview(r *Review, said time.Time) *Review {
	if r == nil {
		return nil
	}
	var words []string
	for _, f := range r.Findings {
		words = append(words, f.Place, f.Wrong)
	}
	if h.mayTell(said, words...) {
		return r
	}
	short := *r
	short.Findings = slices.Clone(r.Findings)
	for i := range short.Findings {
		short.Findings[i].Wrong = leftOutFinding
		if !h.mayTell(said, short.Findings[i].Place) && strings.ContainsAny(short.Findings[i].Place, " \t") {
			short.Findings[i].Place = "" // words, not the name of a file
		}
	}
	return &short
}

func (h *Head) toldCheck(c *Check) *Check {
	if c == nil || h.mayTell(c.At, c.Command, c.Why, c.Output) {
		return c
	}
	return &Check{Command: c.Command, State: c.State, At: c.At, Took: c.Took}
}

// forEngine is a run with only those words that an engine may be told now. order and
// report say what of them is left out.
func (h *Head) forEngine(k kept) (_ kept, order, report bool) {
	if order = !h.mayTellTask(k.Task, k.Said); order {
		k.Task.Title, k.Task.Do, k.Task.Done = earlierWork, orderLeftOut, ""
		k.Language.First = ""
	}
	if report = !h.mayTell(k.Began, k.Report, k.Why, k.Note, strings.Join(k.Join, "\n")); report {
		k.Report, k.Why, k.Note = "", "", ""
		k.Join = slices.Clone(k.Join)
		for i, request := range k.Join {
			file := connect.File(request)
			change := "use " + path.Base(k.Scope.Folder)
			if path.Base(file) == "node.json" {
				change = "list " + path.Base(k.Scope.Folder) + " as a child"
			}
			if strings.ContainsAny(file, " ") || !strings.ContainsAny(file, "./") {
				file = "`" + file + "`"
			}
			k.Join[i] = file + " " + change
		}
	}
	k.Review, k.Check = h.toldReview(k.Review, k.ReviewSaid), h.toldCheck(k.Check)
	return k, order, report
}

// toldRuns are the runs as an engine may see them.
func (h *Head) toldRuns(look bool) ([]Run, error) {
	runs, err := h.runs(look)
	if err != nil || h.needs.MayTell == nil {
		return runs, err
	}
	names := h.forgottenNames(runs)
	for i := range runs {
		r := &runs[i]
		if !h.mayTellTask(r.Task, r.said) {
			r.Task.Title, r.Task.Do, r.Task.Done, r.leftOut = earlierWork, "", "", true
		}
		texts := []string{r.Report, r.Why, r.Unclear, r.ReviewWhy, r.Note, r.Waits}
		if c := r.Connected; c != nil {
			texts = append(texts, c.Failed, c.Said, c.Output)
		}
		ours := r.Follow == acceptInTasks || r.Follow == mergeOrderEnded
		if !ours {
			texts = append(texts, r.Follow)
		}
		if r.Question != nil {
			texts = append(texts, r.Question.Text)
		}
		if !h.mayTell(r.began, texts...) {
			r.Report, r.Why, r.Unclear, r.ReviewWhy, r.Note, r.Waits, r.leftOut = "", "", "", "", "", "", true
			r.Connected = nil
			if !ours {
				r.Follow = ""
			}
			if r.Question != nil {
				r.Question = &Question{ID: r.Question.ID, Text: "(its words are left out)", At: r.Question.At}
			}
		}
		r.Review, r.Check = h.toldReview(r.Review, r.reviewSaid), h.toldCheck(r.Check)
	}
	for i := range runs {
		for _, text := range []*string{&runs[i].Why, &runs[i].Waits, &runs[i].Follow} {
			*text = withoutNames(*text, names)
		}
	}
	return runs, nil
}

// forgottenNames are the titles of work and tasks that no engine may be told.
func (h *Head) forgottenNames(runs []Run) (names []string) {
	for _, r := range runs {
		if !h.mayTellTask(r.Task, r.said) {
			names = append(names, r.Task.Title)
		}
	}
	tasks, _ := h.Tasks()
	for _, t := range tasks {
		if !h.mayTellTask(t, t.Said) {
			names = append(names, t.Title)
		}
	}
	return names
}

// withoutNames takes the names of other work out of a sentence of Marshal.
func withoutNames(text string, names []string) string {
	for _, name := range names {
		text = strings.ReplaceAll(text, "“"+name+"”", "“"+earlierWork+"”")
	}
	return text
}

// toldTasks is the task list as an engine may see it.
func (h *Head) toldTasks() ([]Planned, error) {
	list, err := h.TaskList()
	for i := range list {
		if t := &list[i].Task; !h.mayTellTask(*t, t.Said) {
			t.Title, t.Do, t.Done = earlierWork, "", ""
		}
	}
	return list, err
}

// toldNotes are the requirements and the design for an engine that plans or builds. The
// requirements are the user's standing words, which always go with the work.
func (h *Head) toldNotes(g Goal) string {
	if !h.mayTell(g.DesignSaid, g.Design) {
		g.Design = "There is a design. " + leftOut
	}
	return g.notes()
}

// mayPlan says why the open tasks cannot be given to an engine, or nothing.
func (h *Head) mayPlan(open []Task) error {
	for _, t := range open {
		if !h.mayTellTask(t, t.Said) {
			return errors.New(planTooOld)
		}
	}
	return nil
}

// toldJobs are the jobs as an engine may see them.
func (h *Head) toldJobs(runs []Run) []Job {
	jobs := h.Jobs()
	for i := range jobs {
		j := &jobs[i]
		at := slices.IndexFunc(runs, func(r Run) bool { return j.Run != "" && r.ID == j.Run })
		if at >= 0 {
			j.Title = runs[at].Task.Title
		} else if !h.mayTell(j.Ordered, j.Title) {
			j.Title = earlierWork
		}
		if j.Question != nil && !h.mayTell(j.Ordered, j.Question.Text) {
			j.Question = &Question{ID: j.Question.ID, Text: "(its words are left out)", At: j.Question.At}
		}
		if at >= 0 && j.What == "build" {
			j.Waits = cmp.Or(runs[at].Waits, j.Waits)
			if runs[at].Waits == "" && j.Waits != "" {
				j.Waits = "It waits."
			}
		}
	}
	return jobs
}

// toldEvents are the things that happened as an engine may see them.
func (h *Head) toldEvents(runs []Run) ([]events.Entry, error) {
	all, err := h.lastEvents()
	if err != nil || h.needs.MayTell == nil {
		return all, err
	}
	begun := map[string]time.Time{} // when each order was given
	for _, e := range all {
		if e.Job != "" && begun[e.Job].IsZero() && (e.Text == "started" || e.Text == asksWords) {
			begun[e.Job] = e.At
		}
	}
	for i := range all {
		e := &all[i]
		said, title := begun[e.Job], ""
		if at := slices.IndexFunc(runs, func(r Run) bool { return e.Run != "" && r.ID == e.Run }); at >= 0 {
			said, title = runs[at].began, runs[at].Task.Title
		}
		if title != "" {
			e.Title = title
		} else if !h.mayTell(said, e.Title) {
			e.Title = earlierWork
		}
		if how, _, failed := strings.Cut(e.Text, ": "); failed && !h.mayTell(said, e.Text) {
			e.Text = how
		}
	}
	return all, nil
}

// carefully takes the names of forgotten work out of whatever a tool answers.
func (h *Head) carefully(all []tools.Tool) []tools.Tool {
	if h.needs.MayTell == nil {
		return all
	}
	for i, run := range all {
		all[i].Run = func(ctx context.Context, c tools.Call) (string, error) {
			text, err := run.Run(ctx, c)
			runs, _ := h.SavedRuns()
			names := h.forgottenNames(runs)
			if err != nil {
				err = errors.New(withoutNames(err.Error(), names))
			}
			return withoutNames(text, names), err
		}
	}
	return all
}

// saidOf is when the words of an order were written: now, or when its task was.
func (h *Head) saidOf(t Task) time.Time {
	if t.ID == "" {
		return now()
	}
	tasks, _ := h.Tasks()
	for _, one := range tasks {
		if one.ID == t.ID {
			return one.Said
		}
	}
	return time.Time{}
}

// now is the time in the form in which a record gives it back.
func now() time.Time { return time.Now().UTC().Round(0) }
