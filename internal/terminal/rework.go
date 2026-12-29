package terminal

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What a user can do with a worker's result beside merging it: send it back, let
// it go on, have a merge mended, write to it. And the changes that no worker made.

// figures are what a run has cost and changed, in one line.
func (w *window) figures(r Run) string {
	var parts []string
	if !r.Started.IsZero() && r.Ended.After(r.Started) {
		parts = append(parts, took(r.Ended.Sub(r.Started)))
	}
	if r.Files > 0 {
		files := "1 file"
		if r.Files > 1 {
			files = fmt.Sprintf("%d files", r.Files)
		}
		parts = append(parts, fmt.Sprintf("%s changed, +%d −%d", files, r.Added, r.Removed))
	}
	if r.TokensIn > 0 {
		parts = append(parts, grouped(r.TokensIn)+" tokens in")
	}
	if r.TokensOut > 0 {
		parts = append(parts, grouped(r.TokensOut)+" tokens out")
	}
	if r.Check != nil {
		switch r.Check.State {
		case "passed", "failed":
			parts = append(parts, "tests "+r.Check.State)
		default:
			parts = append(parts, "tests not run")
		}
	}
	return strings.Join(parts, between)
}

func took(d time.Duration) string {
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

// rework are the buttons for more work on a run. with is the engine for it.
func (w *window) rework(r Run, with *pick, back func()) []row {
	n := w.needs.Work
	var rows []row
	start := func(label, order string, mends bool, do func(context.Context, string, Choice) <-chan Event) {
		rows = append(rows, push(label, func() {
			w.startJob(job{what: "build", id: r.ID, title: "Build: " + r.name(), mends: mends}, order, nil, with,
				func(ctx context.Context, c Choice) <-chan Event { return do(ctx, r.ID, c) })
		}))
	}
	if r.State == RunRunning {
		if r.Still && !r.Paused && n.SendAgain != nil {
			rows = append(rows, push("Stop and send again", func() { w.sendAgain(r.ID, back) }))
		}
		if n.Tell != nil {
			rows = append(rows, push("Write to the worker", func() { w.openTell(r.ID, back) }))
		}
		if r.Open && n.LetFinish != nil {
			rows = append(rows, push("Let it finish", func() { w.letFinish(r.ID, back) }))
		}
		if !r.Asks && w.pausable(r.Paused) {
			label := "Pause it"
			if r.Paused {
				label = "Let it go on"
			}
			rows = append(rows, push(label, func() { w.setPaused(r.ID, !r.Paused, back) }))
		}
		return rows
	}
	if r.Branch == "" || r.takenUp {
		return nil
	}
	if (r.State == RunStopped || r.State == RunFailed) && n.GoOn != nil {
		start("Let it go on from there", "Go on from what is done: "+r.name(), false, n.GoOn)
	}
	if r.Conflict && r.State != RunAccepted && n.Mend != nil {
		start("Let a worker mend the merge", "Bring both changes together: "+r.name(), true, n.Mend)
	}
	if n.Return != nil && r.State != RunAccepted {
		rows = append(rows, push("Send it back with a word", func() { w.openReturn(r, with, back) }))
	}
	if r.Reopens && n.Reopen != nil {
		rows = append(rows, push("Go on in its own session", func() { w.openReopen(r, back) }))
	}
	return rows
}

func (w *window) fixButtons(r Run, button func(string, func()), back func()) {
	fix := w.needs.Work.FixAgain
	if fix == nil {
		return
	}
	send := func(words string) func() {
		return w.treeAction(r, func() error { return fix(w.ctx, r.ID, r.Decision, words) })
	}
	button("Fix again", send(""))
	button("Add instructions", func() {
		text := &editor.Text{}
		submit := func() {
			back()
			send(strings.TrimSpace(text.String()))()
		}
		w.openSheet(&sheet{title: r.name(), wide: true, back: back, field: text, label: "Optional instructions", enter: submit,
			rows: func(int) []row { return []row{push("Fix again", submit)} }})
	})
}

// openReturn asks what is to be different. The reviewer's findings go along
// unless the user takes them out.
func (w *window) openReturn(r Run, with *pick, back func()) {
	text := &editor.Text{}
	found := r.Review != nil && len(r.Review.Findings) > 0
	along := found
	send := func() {
		parts := []string{strings.TrimSpace(text.String())}
		if along {
			lines := []string{"A reviewer found:"}
			for _, f := range r.Review.Findings {
				lines = append(lines, "- "+strings.TrimSpace(strings.TrimSpace(f.Place)+" "+f.Wrong))
			}
			parts = append(parts, strings.Join(lines, "\n"))
		}
		order := strings.TrimSpace(strings.Join(parts, "\n\n"))
		if order == "" {
			w.notice = "Write first what is to be different."
			return
		}
		w.startJob(job{what: "build", id: r.ID, title: "Build: " + r.name()}, order, nil, with,
			func(ctx context.Context, c Choice) <-chan Event { return w.needs.Work.Return(ctx, r.ID, order, c) })
	}
	w.openSheet(&sheet{title: "Send it back", wide: true, back: back, field: text, label: "What is to be different?", enter: send,
		rows: func(int) []row {
			var rows []row
			if found {
				note := "off"
				if along {
					note = "on"
				}
				r := item("The reviewer's findings go along", note, func() { along = !along })
				r.Mark = along
				rows = append(rows, r)
			}
			rows = append(rows, with.rows(w)...)
			return append(rows, push("Send it back", send))
		}})
}

// openTell writes to a worker that is at work.
func (w *window) openTell(run string, back func()) {
	text := &editor.Text{}
	var p *page
	send := func() {
		said := strings.TrimSpace(text.String())
		if said == "" || p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			err := w.needs.Work.Tell(w.ctx, run, said)
			return func() {
				if err != nil {
					return
				}
				w.notice = "The worker has your message."
				if k := w.jobOf(run); k != nil && k.turn != nil {
					w.add(k, screen.Entry{Kind: screen.You, At: w.clock(w.now()), Text: said})
				}
				if w.page == p {
					back()
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Write to the worker", wide: true, back: back, field: text, label: "What is it to know?", enter: send,
		rows: func(int) []row { return []row{push("Send it", send)} }})
}

// jobOf is the newest job of a run that this window follows, or nil.
func (w *window) jobOf(run string) *talk {
	for _, k := range slices.Backward(w.jobs) {
		if k.job.what == "build" && k.job.id == run {
			return k
		}
	}
	return nil
}

// openReplan asks how the tasks are to be split instead.
func (w *window) openReplan() {
	text, with := &editor.Text{}, w.pickFor("plan")
	start := func() {
		said := strings.TrimSpace(text.String())
		if said == "" {
			w.notice = "Write first how it is to be split."
			return
		}
		w.startJob(job{what: "plan", title: "Plan", task: "anew"}, said, nil, with,
			func(ctx context.Context, c Choice) <-chan Event { return w.needs.Work.Replan(ctx, said, c) })
	}
	w.openSheet(&sheet{title: "Split it differently", wide: true, back: w.openBuild, field: text, label: "What is to be different?", enter: start,
		rows: func(int) []row { return append(with.rows(w), push("Split it anew", start)) }})
}

// running are the workers, plans and reviews of this window that are at work.
func (w *window) running() []*talk {
	return slices.DeleteFunc(slices.Clone(w.jobs), func(k *talk) bool { return k.turn == nil || k.turn.stopped || !w.stoppable(k) })
}

// stopAll stops them, and the workers that were started elsewhere. What waits for an engine
// does not begin.
func (w *window) stopAll(also []Run) {
	w.early = nil
	for _, k := range w.running() {
		w.stop(k)
	}
	stop := w.needs.Work.StopJob
	if stop == nil {
		return
	}
	w.later(func() func() {
		for _, r := range also {
			if r.State == RunRunning {
				stop(r.ID)
			}
		}
		return func() { w.notice = "All work is being stopped." }
	})
}

// openSources lists the changes beside those of the workers.
func (w *window) openSources() {
	var all []Source
	var reviews []OwnReview
	read := false
	p := w.openSheet(&sheet{title: "What has changed", back: w.openFunctions, rows: func(width int) []row {
		var rows []row
		if read && len(all) == 0 {
			rows = words("Nothing has changed here.", screen.Quiet, 0, width)
		}
		for _, s := range all {
			rows = append(rows, item(s.Name, s.Note, func() { w.openSource(s) }))
		}
		return append(rows, w.reviewItems(reviews)...)
	}})
	get := func() (func(), error) {
		got, err := w.needs.Work.Sources(w.ctx)
		found, err2 := w.ownReviews()
		return func() { all, reviews, read = got, found, err == nil }, cmp.Or(err, err2)
	}
	p.sheet.again = func() func() (func(), error) { return get } // files change without Marshal
	w.load(p, "", get)
}

func (w *window) openSource(s Source) {
	n, with := w.needs.Work, w.pickFor("review")
	w.openChanges(s.Name, w.openSources, func(ctx context.Context) (Diff, error) {
		if n.Changes == nil {
			return Diff{}, errors.New("These changes cannot be shown in this window.")
		}
		return n.Changes(ctx, s.ID)
	}, func() []row {
		if n.ReviewChanges == nil {
			return nil
		}
		return append(with.rows(w), push("Let fresh eyes look at it", func() {
			w.startJob(job{what: "look", run: s.ID, title: "Review: " + s.Name}, "Review: "+s.Name, nil, with,
				func(ctx context.Context, c Choice) <-chan Event { return n.ReviewChanges(ctx, s.ID, c) })
		}), gap())
	})
}

// waits reports whether a run is finished and waits for the user's word.
func (r Run) waits() bool {
	return r.decidableBreak() || r.State == RunFinished && r.Branch != "" && !r.Empty && !r.GoneOn && !r.takenUp
}

const pressResult = "result.0"

// askResults looks for work that waits for the user: a result, a limit or a missing account.
func (w *window) askResults() {
	if w.needs.Work.Runs == nil {
		return
	}
	w.resultsAsked++
	ask := w.resultsAsked
	project := w.tree
	w.later(func() func() {
		all, err := w.runs()
		waiting := slices.DeleteFunc(slices.Clone(all), func(r Run) bool { return !r.waits() && !r.met() })
		return func() {
			if project != w.tree || err != nil && len(all) == 0 || ask < w.resultsShown {
				return
			}
			w.resultsShown = ask
			if project != nil {
				project.work = nil
				for id, connection := range project.joining {
					if !slices.ContainsFunc(all, func(r Run) bool { return r.ID == id && r.joinChoice() == connection }) {
						delete(project.joining, id)
					}
				}
				for _, r := range all {
					if r.GoneOn || r.takenUp && r.State != RunRunning || r.Settled || r.State == RunAccepted || r.State == RunDeclined {
						continue
					}
					if r.Joining || r.CanUndoJoin || r.TreeCheck != nil || len(r.Connections) > 0 || r.Why == stalePlace || r.Why == uncommittedPlace {
						project.work = append(project.work, r)
					}
				}
			}
			for _, r := range all { // first what worked: an older limit does not count then
				if r.State == RunFinished || r.State == RunAccepted {
					w.workedAt(r.Engine, r.Ended)
				}
			}
			for _, r := range all {
				if r.State == RunFailed || r.State == RunStopped {
					w.meets(r.Limit, r.Ended)
				}
			}
			w.putCuts(func() { w.cutWork = cutRuns(all) })
			w.settleWork(all)
			before := w.calls()
			if w.results = waiting; w.calls() != before {
				w.moved = w.now()
			}
		}
	})
}

func (w *window) openResults() {
	if len(w.results) == 1 {
		w.openRun(w.results[0].ID, w.openFunctions)
		return
	}
	w.openRuns("Waits for your word", func(r Run) bool { return r.waits() || r.met() })
}
