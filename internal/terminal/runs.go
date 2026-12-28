package terminal

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

var runWords = map[RunState]string{RunRunning: "at work", RunFinished: "finished", RunStopped: "stopped",
	RunFailed: "failed", RunAccepted: "accepted", RunDeclined: "declined"}

func (r Run) name() string {
	if name := oneLine(r.Task.Title); name != "" {
		return name
	}
	return oneLine(r.Task.Do)
}

// runStatus pairs a result with its end time. A waiting job has no work clock.
func (w *window) runStatus(r Run) (state, clock, reason string) {
	if r.State != RunRunning {
		if r.Ended.IsZero() && !r.Started.IsZero() {
			return r.word(), w.clock(r.Started) + " (start)", ""
		}
		return r.word(), w.clock(r.Ended), ""
	}
	if r.Asks || r.Paused {
		return r.word(), "", ""
	}
	if k := w.withID(r.ID); k != nil && k.turn != nil && k.job.standing != "" {
		return "waiting", "", oneLine(k.job.standing)
	}
	return r.word(), w.clock(r.Started), ""
}

// openRuns lists the workers that fit, all when fits is nil.
func (w *window) openRuns(name string, fits func(Run) bool) {
	var runs []Run
	read, old := false, false
	p := w.openSheet(&sheet{title: name, wide: true, back: w.openFunctions, rows: func(width int) []row {
		var rows []row
		if n := len(slices.DeleteFunc(slices.Clone(runs), func(r Run) bool { return r.State != RunRunning })); n > 1 && w.needs.Work.StopJob != nil {
			some := func(is func(Run) bool) bool { return slices.ContainsFunc(runs, is) }
			rows = append(rows, w.pauseRows(some(func(r Run) bool { return r.State == RunRunning && !r.Asks && !r.Paused }),
				some(func(r Run) bool { return r.State == RunRunning && r.Paused }), func() { w.readAgain() })...)
			rows = append(rows, push("Stop all work", func() { w.stopAll(runs) }), gap())
		}
		earlier := 0
		for _, r := range runs {
			if r.GoneOn || r.earlierTry() {
				if earlier++; !old {
					continue
				}
			}
			state, clock, _ := w.runStatus(r)
			rows = append(rows, item(r.name(), strings.TrimSpace(state+"  "+clock), func() {
				w.openRun(r.ID, func() { w.openRuns(name, fits) })
			}))
			rows = append(rows, words(w.figures(r), screen.Quiet, 2, width)...)
			rows = append(rows, words(r.Warning, screen.Wrong, 2, width)...)
		}
		if earlier > 0 && !old {
			label := "Show 1 earlier version"
			if earlier > 1 {
				label = fmt.Sprintf("Show %d earlier versions", earlier)
			}
			rows = append(rows, gap(), push(label, func() { old, w.moved = true, w.now() }))
		}
		if read && len(runs) == 0 {
			rows = words("There is no such work yet.", screen.Quiet, 0, width)
		}
		return rows
	}})
	list := func() (func(), error) {
		all, err := w.runs()
		if fits != nil {
			all = slices.DeleteFunc(slices.Clone(all), func(r Run) bool { return !fits(r) })
		}
		return func() { runs, read = all, err == nil }, err
	}
	w.load(p, "", list)
	p.sheet.again = func() func() (func(), error) { return list }
}

// openRun shows one worker: how it stands, what it wrote, what a reviewer found,
// and what can be done with its work.
func (w *window) openRun(id string, back func()) {
	n := w.needs.Work
	var run *Run
	var p *page
	with := w.pickFor("review")
	moved := ""     // where the user's own files are that were in the way of a merge
	merged := false // also when only something after the merge has failed
	read := func() (func(), error) {
		all, err := w.runs()
		i := slices.IndexFunc(all, func(r Run) bool { return r.ID == id })
		if i < 0 {
			if err == nil {
				err = errGone
			}
			return nil, err
		}
		if r := &all[i]; (r.Limit != nil || r.AccountGone) && n.Accounts != nil && n.GoOnWith != nil {
			r.accounts = n.Accounts(id)
		}
		return func() { run, with.from = &all[i], all[i] }, err
	}
	list := func() { w.load(p, "", read) }
	decide := func(decision string, do func(context.Context, string) (Delivery, error), say func(Delivery) string) func() {
		return func() {
			if p.waiting {
				return
			}
			w.load(p, "", func() (func(), error) {
				d, err := do(w.ctx, id)
				now := func() {}
				if err != nil { // it can say now what is in the way
					if again, failed := read(); failed == nil {
						now = again
					}
				}
				return func() {
					now()
					merged = merged || d.Into != ""
					if err != nil && err.Error() == stalePlace && w.page == p && w.needs.Tree.Map != nil && w.needs.Tree.ChoosePlace != nil {
						w.placeMap(0, id, decision)
						w.notice = stalePlace
					}
					if err == nil {
						w.notice = say(d)
						list()
						w.askResults()
					}
				}, err
			})
		}
	}
	p = w.openSheet(&sheet{title: "Work", wide: true, back: back, rows: func(width int) []row {
		if run == nil {
			return nil
		}
		r := *run
		engine, model := w.named(r.Engine, r.Model)
		rows := words(r.name(), screen.Normal, 0, width)
		state, clock, reason := w.runStatus(r)
		rows = append(rows, words(strings.Join(slices.DeleteFunc([]string{state, engine, model, r.Effort, r.Mode.Name, clock},
			func(s string) bool { return s == "" }), " · "), screen.Quiet, 0, width)...)
		rows = append(rows, words(reason, screen.Quiet, 0, width)...)
		rows = append(rows, words(w.figures(r), screen.Quiet, 0, width)...)
		limited := w.limitRows(r, width)
		if why := r.whyNow(); why != "" && len(limited) == 0 { // those say the same as it is now, and it can be long ago
			rows = append(rows, words(why, screen.Wrong, 0, width)...)
			if r.TreeCheck != nil {
				rows = append(rows, gap())
			}
		}
		if c := r.TreeCheck; c != nil {
			findings := c.Lines(w.tree.details[id])
			rows = append(rows, words(findings, screen.Wrong, 0, width)...)
			if !w.tree.details[id] && findings != c.Lines(true) {
				rows = append(rows, push("Show all", func() { w.tree.details[id] = true }))
			}
			for _, l := range c.Limits {
				rows = append(rows, words(l, screen.Quiet, 0, width)...)
			}
		}
		if (r.Why == stalePlace || r.Why == uncommittedPlace) && w.needs.Tree.Map != nil && w.needs.Tree.ChoosePlace != nil {
			rows = append(rows, push("Open the map", func() { w.placeMap(0, id, r.Decision) }))
		}
		rows = append(rows, words(r.Warning, screen.Wrong, 0, width)...)
		rows = append(rows, words(moved, screen.Normal, 0, width)...)
		if r.Empty {
			rows = append(rows, words("It has changed nothing.", screen.Quiet, 0, width)...)
		}
		if r.GoneOn {
			said := "Another worker went on from this work."
			if r.State != RunAccepted {
				said += " The newest version has it all, so that is the one to merge."
			}
			rows = append(rows, words(said, screen.Quiet, 0, width)...)
			if r.Next != "" {
				rows = append(rows, push("Show the newest version", func() { w.openRun(r.Next, func() { w.openRun(id, back) }) }))
			}
		}
		if r.Reviewing && r.State != RunRunning {
			rows = append(rows, words("Somebody reviews it now. What is found stands here afterwards.", screen.Quiet, 0, width)...)
		}
		if r.takenUp {
			rows = append(rows, words("A worker goes on with it now. You decide about it when that one has ended.", screen.Quiet, 0, width)...)
		}
		// Work that was accepted or declined is not merged any more, so nothing warns about that.
		unmerged := r.State != RunRunning && r.State != RunAccepted && r.State != RunDeclined && r.Branch != "" && !r.Empty
		if unmerged && len(r.Dropped) > 0 {
			rows = append(rows, droppedRows(r.Dropped, width)...)
		} else if unmerged && w.mends(r) {
			rows = append(rows, words("This brings your own changes and those of a worker together. Where both had changed the same place, a line of yours may be gone. Look at the changes before you merge it.", screen.Wrong, 0, width)...)
		}
		rows = append(rows, limited...)
		if b := r.Button; b != nil && w.needs.Press != nil {
			rows = append(rows, push(b.Title, func() { w.press(*b) }))
		}
		rows = append(rows, gap())

		at := slices.IndexFunc(w.jobs, func(k *talk) bool { return k.job.what == "build" && k.job.id == id })
		ended := r.State != RunRunning && r.Branch != ""
		switch {
		case at >= 0:
			rows = append(rows, push("Show how it went", func() { w.page = nil; w.look(w.jobs[at]) }))
		case r.State == RunRunning && n.Watch != nil:
			rows = append(rows, push("Watch it work", func() { w.watch(r) }))
		}
		if r.State == RunRunning && n.StopJob != nil {
			rows = append(rows, push("Stop it", func() {
				w.later(func() func() {
					n.StopJob(id)
					return func() { w.notice = "The worker is being stopped."; list() }
				})
			}))
		}
		if ended && n.Diff != nil {
			rows = append(rows, push("Show the changes", func() { w.openDiff(id, func() { w.openRun(id, back) }) }))
		}
		again := w.rework(r, with, func() { w.openRun(id, back) })
		if ended && (n.Review != nil || len(again) > 0) {
			rows = append(rows, with.rows(w)...)
		}
		rows = append(rows, again...)
		if ended && n.Review != nil && !r.Reviewing {
			rows = append(rows, push("Let fresh eyes look at it", func() {
				w.startJob(job{what: "review", run: id, title: "Review: " + r.name()}, "Review: "+r.name(), nil, with.now(w),
					func(ctx context.Context, c Choice) <-chan Event { return n.Review(ctx, id, c) })
			}))
		}
		if ended && !r.Empty && n.Check != nil {
			rows = append(rows, push("Run the tests on it", func() { w.checkJob(id, r.name()) }))
		}
		aside := func() {
			if n.Decline != nil {
				decline := func(ctx context.Context, id string) (Delivery, error) {
					return n.Decline(ctx, id, r.Decision)
				}
				rows = append(rows, push("Decline", decide(r.Decision, decline, func(d Delivery) string {
					return cmp.Or(d.Note, "The work was declined. It is not lost: it stays under All workers.")
				})))
			}
		}
		if ended && !merged && r.Empty && (r.met() || r.waitsCut()) { // it does not wait any more then
			aside()
		}
		if r.Branch == "" && (r.waitsCut() || r.State == RunFailed && !r.GoneOn && !r.takenUp && !r.Settled) {
			if r.waitsCut() {
				rows = append(rows, words("The worker had not begun yet.", screen.Quiet, 0, width)...)
			}
			if n.Build != nil {
				rows = append(rows, with.rows(w)...)
				rows = append(rows, push("Build it now", func() { w.build(r.Task, with) }))
			}
			aside()
		}
		canDecide := ended && !merged && !r.Empty && !r.takenUp && r.State != RunAccepted && n.Accept != nil
		if canDecide && !r.breaksTree() && !r.GoneOn && r.State != RunDeclined {
			if r.Joining {
				rows = append(rows, words("Connecting the branch…", screen.Normal, 0, width)...)
			} else if len(r.Connections) > 0 {
				rows = append(rows, words(r.Connections[0].Text, screen.Normal, 0, width)...)
			}
			w.joinButtons(r, func(label string, do func()) { rows = append(rows, push(label, do)) })
		}
		if canDecide && r.State != RunDeclined && (r.decidableBreak() || !r.breaksTree() && !r.Joining && !r.needsJoin()) {
			conversation := r.Conversation
			if conversation == "" {
				conversation = w.main.conversation
			}
			label := "Accept"
			switch {
			case r.decidableBreak():
			case r.GoneOn: // the newest one can have come to nothing
				label = "Merge this earlier version into " + cmp.Or(r.Into, "your branch")
			case r.Into != "":
				label = "Accept into " + r.Into
			}
			accept := func(ctx context.Context, id string) (Delivery, error) {
				return n.Accept(ctx, id, r.Decision, conversation)
			}
			rows = append(rows, push(label, decide(r.Decision, accept, func(d Delivery) string { return "The work is now in " + d.Into + "." })))
			if len(r.InTheWay) > 0 && n.AcceptPast != nil {
				rows = append(rows, words("Changes of yours that are in no commit are in the way:", screen.Normal, 0, width)...)
				for _, f := range r.InTheWay {
					rows = append(rows, words(f, screen.Quiet, 2, width)...)
				}
				past := func(aside bool) func() {
					said := ""
					return decide(r.Decision, func(ctx context.Context, id string) (d Delivery, err error) {
						if d, said, err = n.AcceptPast(ctx, id, r.Decision, conversation, r.InTheWay, aside); err != nil && said != "" {
							err = errors.New(said + " " + err.Error()) // where the files are matters more now
						}
						return d, err
					}, func(d Delivery) string {
						moved = said
						return "The work is now in " + d.Into + "."
					})
				}
				rows = append(rows, push("Commit my changes, then merge", past(false)), push("Put my changes aside, then merge", past(true)))
			}
		}
		if canDecide && r.State != RunDeclined && !r.GoneOn {
			if r.decidableBreak() {
				w.fixButtons(r, func(label string, do func()) { rows = append(rows, push(label, do)) }, func() { w.openRun(id, back) })
			}
			aside()
		}
		if r.ReviewWhy != "" {
			rows = append(rows, gap())
			rows = append(rows, words("The last review did not come to its end. "+r.ReviewWhy, screen.Wrong, 0, width)...)
		}
		rows = append(rows, testRows(r.Check, w.clock, width)...)
		if v := r.Review; v != nil {
			rows = append(append(rows, gap(), title("The review")), w.reviewRows(v, width)...)
		}
		if strings.TrimSpace(r.Report) != "" {
			rows = append(rows, gap(), title("What the worker wrote"))
			rows = append(rows, words(screen.Words(r.Report, width), screen.Normal, 0, width)...)
		}
		return rows
	}})
	list()
	p.sheet.again = func() func() (func(), error) { return read }
}

// droppedMost is how many lines of one file are named.
const droppedMost = 10

// droppedRows are the lines of the user that would go with a merge.
func droppedRows(all []Dropped, width int) []row {
	rows := words("If you merge this, this goes that stands in your branch now:", screen.Wrong, 0, width)
	for _, d := range all {
		rows = append(rows, words(d.Path, screen.Quiet, 2, width)...)
		for i, l := range d.Lines {
			if i == droppedMost {
				rows = append(rows, words(fmt.Sprintf("… and %d more", len(d.Lines)-i), screen.Quiet, 4, width)...)
				break
			}
			rows = append(rows, words("− "+strings.TrimSpace(l), screen.Wrong, 4, width)...)
		}
	}
	return rows
}

// mends reports whether a run of this window brings changes together after a refused merge.
func (w *window) mends(r Run) bool {
	return slices.ContainsFunc(w.jobs, func(k *talk) bool { return k.job.mends && k.job.told && k.job.id == r.ID })
}

// testsMost is how many of the last lines of the tests are shown.
const testsMost = 30

// testRows tell how the project's tests ended. What did not run is never shown as
// passed.
func testRows(t *TestRun, clock func(time.Time) string, width int) []row {
	if t == nil {
		return nil
	}
	said, tone := "They did not run.", screen.Wrong
	switch t.State {
	case "passed":
		said, tone = "They passed.", screen.Fine
	case "failed":
		said = "They failed."
	}
	facts := []string{t.Command, clock(t.At)}
	if t.Took > 0 {
		facts = append(facts, took(t.Took))
	}
	rows := append([]row{gap(), title("The tests")}, words(said, tone, 0, width)...)
	rows = append(rows, words(t.Why, screen.Normal, 0, width)...)
	rows = append(rows, words(strings.Join(slices.DeleteFunc(facts, func(s string) bool { return s == "" }), between), screen.Quiet, 0, width)...)
	if t.State == "passed" {
		return rows
	}
	printed := words(strings.TrimRight(t.Output, " \n"), screen.Quiet, 2, width)
	return append(rows, printed[max(len(printed)-testsMost, 0):]...)
}

// watch follows a worker that was started elsewhere.
func (w *window) watch(r Run) {
	ctx, cancel := context.WithCancel(w.ctx)
	w.later(func() func() {
		events, ok := w.needs.Work.Watch(ctx, r.ID)
		return func() {
			if !ok {
				cancel()
				w.notice = "This work has ended or runs in another Marshal."
				return
			}
			if k := w.withID(r.ID); k != nil { // it was found in the meantime
				standing{events: events, cancel: cancel}.drop()
				w.closePage()
				w.look(k)
				return
			}
			j := job{id: r.ID, told: true, what: "build", title: "Build: " + r.name()}
			j.worker(r)
			w.follow(j, r.name(), nil,
				&turn{cancel: cancel, followed: true, since: r.Started}, func() <-chan Event { return events })
		}
	})
}

// worker says in a job which engine works there. Its names are not kept in words: the
// list of the engines may come only after it; see atWork.
func (j *job) worker(r Run) {
	j.ran, j.permission = r, cmp.Or(r.Mode.ID, j.permission)
	j.with.EngineID = cmp.Or(r.Engine, j.with.EngineID)
}

// linesMost is how many lines of one file are shown: enough to read, and few
// enough to paint.
const linesMost = 1000

// openDiff shows the changed files; a click opens the lines of one in its place.
func (w *window) openDiff(id string, back func()) {
	w.openChanges("Changes", back, func(ctx context.Context) (Diff, error) { return w.needs.Work.Diff(ctx, id) }, nil)
}

// openChanges shows changes from anywhere, under the rows that above gives.
func (w *window) openChanges(name string, back func(), get func(context.Context) (Diff, error), above func() []row) {
	var diff *Diff
	open := -1
	p := w.openSheet(&sheet{title: name, wide: true, back: back, rows: func(width int) []row {
		if diff == nil {
			return nil
		}
		if len(diff.Files) == 0 {
			return words("Nothing was changed here.", screen.Quiet, 0, width)
		}
		var rows []row
		if above != nil {
			rows = above()
		}
		return append(rows, w.fileRows(diff.Files, &open, width)...)
	}})
	w.load(p, "", func() (func(), error) {
		d, err := get(w.ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			diff = &d
			if len(d.Files) == 1 {
				open = 0
			}
		}, nil
	})
}

// fileRows are changed files, one of them with its lines when it is open.
func (w *window) fileRows(files []Changed, open *int, width int) []row {
	var rows []row
	for i, f := range files {
		name := f.Path
		if f.Was != "" && f.Was != f.Path {
			name = f.Was + " → " + f.Path
		}
		change := f.Change
		if change == "added" {
			change = "New file"
		}
		rows = append(rows, item(name, fmt.Sprintf("%s  +%d −%d", change, f.Added, f.Removed), func() {
			if *open == i {
				*open = -1
			} else {
				*open = i
			}
			w.moved = w.now()
		}))
		if i == *open {
			rows = append(rows, lineRows(f, width)...)
		}
	}
	return rows
}

func lineRows(f Changed, width int) []row {
	if f.Binary {
		return words("This file has no lines to show.", screen.Quiet, 2, width)
	}
	var rows []row
	for i, l := range f.Lines {
		if i == linesMost {
			return append(rows, words(fmt.Sprintf("%d more lines are not shown.", len(f.Lines)-i), screen.Quiet, 2, width)...)
		}
		mark, tone, number := "  ", screen.Quiet, l.New
		switch l.Kind {
		case "added":
			mark, tone = "+ ", screen.Fine
		case "removed":
			mark, tone, number = "− ", screen.Wrong, l.Old
		}
		rows = append(rows, row{Row: screen.Row{Button: screen.Button{Label: fmt.Sprintf("%5d %s%s", number, mark, l.Text)}, Words: true, Tone: tone}})
	}
	return rows
}
