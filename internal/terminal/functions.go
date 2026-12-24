package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// job is one use of a function. Its talk is shown in the place of the
// conversation, and it goes on while something else is shown.
type job struct {
	id    string // from its events
	what  string // "plan", "build" or "review"
	run   string // of a review: the run it looks at
	title string

	with       Choice // what it was given to
	name       string // the same in words, when only those are known
	permission string // the mode its engine went into since
}

// openFunctions shows Plan, Build, Review and Deliver, and what is at work.
func (w *window) openFunctions() {
	n := w.needs.Work
	var all []Function
	var p *page
	list := func() {
		w.load(p, "", func() (func(), error) {
			got := n.Functions(w.ctx)
			return func() { all = got }, nil
		})
	}
	prepare := func() {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if err := n.Prepare(w.ctx); err != nil {
				return nil, err
			}
			got := n.Functions(w.ctx)
			return func() { all = got }, nil
		})
	}
	p = w.openSheet(&sheet{title: "Functions", rows: func(width int) []row {
		var rows []row
		for _, f := range all {
			r := item(f.Name, "", w.function(f.ID))
			does := f.Does
			if !f.Ready {
				r.Off, r.do = true, nil
				does = f.Why
			}
			if len(rows) > 0 {
				rows = append(rows, gap())
			}
			rows = append(append(rows, r), words(does, screen.Quiet, 2, width)...)
			if b := f.Prepare; !f.Ready && b != nil && n.Prepare != nil {
				r := push(b.Button, prepare)
				r.Indent = 2
				rows = append(append(rows, words(b.Does, screen.Normal, 2, width)...), r)
			}
		}
		if len(w.jobs) > 0 {
			rows = append(rows, gap(), title("Since this start"))
			for i := len(w.jobs) - 1; i >= 0; i-- {
				k := w.jobs[i]
				state := "ended"
				if k.turn != nil {
					state = strings.ToLower(w.state(k))
				}
				rows = append(rows, item(k.job.title, state, func() { w.page = nil; w.look(k) }))
			}
		}
		if n.Sources != nil {
			rows = append(rows, gap(), item("What has changed", "", w.openSources))
		}
		if len(w.running()) > 1 {
			rows = append(rows, gap(), push("Stop all work", func() { w.stopAll(nil) }))
		}
		if n.Runs != nil {
			rows = append(rows, gap(), item("All workers", "", func() { w.openRuns("All workers", nil) }))
		}
		return rows
	}})
	if n.Functions == nil {
		p.failed = "The functions cannot be reached from this window."
		return
	}
	list()
}

// function is what a click on a function does, nil when it cannot be used here.
func (w *window) function(id string) func() {
	n := w.needs.Work
	switch {
	case id == "plan" && n.Plan != nil:
		return w.openPlan
	case id == "build" && n.Build != nil:
		return w.openBuild
	case id == "review" && n.Review != nil && n.Runs != nil:
		return func() {
			w.openRuns("Review: whose work?", func(r Run) bool { return r.State != RunRunning && r.Branch != "" })
		}
	case id == "deliver" && n.Runs != nil:
		return func() {
			w.openRuns("Deliver: whose work?", func(r Run) bool {
				return r.State != RunRunning && r.State != RunAccepted && r.Branch != ""
			})
		}
	}
	return nil
}

// openPlan asks what is to be planned. What stands in the message box already is
// taken over.
func (w *window) openPlan() {
	text := &editor.Text{}
	draft, taken, with := w.written(), w.files, w.pickFor("plan")
	text.Set(strings.TrimSpace(draft))
	start := func() {
		order := strings.TrimSpace(text.String())
		if order == "" {
			w.notice = "Write first what is to be done."
			return
		}
		if w.startJob(job{what: "plan", title: "Plan"}, order, taken, with.now(w), func(ctx context.Context, c Choice) <-chan Event {
			return w.needs.Work.Plan(ctx, order, taken, c)
		}) && draft != "" && w.written() == draft {
			w.emptyBox()
		}
	}
	w.openSheet(&sheet{title: "Plan", wide: true, back: w.openFunctions, field: text, label: "What is to be done?", enter: start,
		rows: func(width int) []row {
			var rows []row
			for _, f := range taken {
				rows = append(rows, words("+ "+f.Name, screen.Quiet, 0, width)...)
			}
			rows = append(rows, with.rows(w)...)
			return append(rows, push("Split it into tasks", start))
		}})
}

func (w *window) build(t Task, with *pick) {
	name := t.Title
	if name == "" {
		name = t.Do
	}
	text := strings.Join(slices.DeleteFunc([]string{t.Title, t.Do}, func(s string) bool { return strings.TrimSpace(s) == "" }), "\n")
	w.startJob(job{what: "build", title: "Build: " + name}, text, nil, with.now(w), func(ctx context.Context, c Choice) <-chan Event {
		return w.needs.Work.Build(ctx, t, c)
	})
}

// openBuild shows the tasks: a click gives one to a new worker. Another piece of
// work can be written down.
func (w *window) openBuild() {
	n := w.needs.Work
	text, with := &editor.Text{}, w.pickFor("build")
	w.askComputer()
	var a arrangements
	var p *page
	start := func() {
		if do := strings.TrimSpace(text.String()); do != "" {
			w.build(Task{Do: do}, with)
		} else {
			w.notice = "Write first what is to be built, or click a task."
		}
	}
	remove := func(t Task) func() {
		if n.RemoveTask == nil {
			return nil
		}
		return func() {
			if p.waiting {
				return
			}
			w.load(p, "", func() (func(), error) {
				err := n.RemoveTask(t.ID)
				if err != nil || n.Tasks == nil {
					return nil, err
				}
				got, err := w.readArranged()
				return func() { a = got }, err
			})
		}
	}
	p = w.openSheet(&sheet{title: "Build", wide: true, back: w.openFunctions, field: text, label: "What is to be built?", enter: start,
		rows: func(width int) []row {
			var rows []row
			for _, warning := range w.warnings {
				rows = append(rows, words(warning, screen.Wrong, 0, width)...)
			}
			rows = append(append(rows, with.rows(w)...), push("Give it to a worker", start))
			// Above the tasks, which come later and would push it away.
			if slices.ContainsFunc(w.jobs, func(k *talk) bool { return k.turn != nil && k.job.what == "plan" }) {
				// Saving the text would drop what the plan is about to add.
				rows = append(rows, words("The tasks can be changed when the plan is ready.", screen.Quiet, 0, width)...)
			} else if n.TasksText != nil && n.SaveTasks != nil {
				rows = append(rows, push("Change the tasks", w.openTasks))
			}
			if len(a.tasks) > 0 && n.Replan != nil {
				rows = append(rows, push("Split it differently", w.openReplan))
			}
			if len(a.tasks) > 0 && n.Arrange != nil {
				rows = append(rows, push("Arrange the tasks", w.openArrange))
			}
			if len(a.tasks) > 0 {
				rows = append(rows, gap(), title("Or one of the tasks"))
			}
			for _, t := range a.tasks {
				name := t.Title
				if name == "" {
					name = t.Do
				} else if t.Do != "" && t.Do != t.Title {
					name += " – " + strings.Join(strings.Fields(t.Do), " ")
				}
				r := item(name, "", func() { w.build(t, with) })
				if r.side = remove(t); r.side != nil {
					r.Side.Label = "Remove"
				}
				rows = append(rows, r)
				rows = append(rows, words(a.words(t.ID), screen.Quiet, 2, width)...)
			}
			return rows
		}})
	if n.Tasks != nil {
		w.load(p, "", func() (func(), error) {
			got, err := w.readArranged()
			return func() { a = got }, err
		})
	}
}

// openTasks lets the user change the task list as plain text.
func (w *window) openTasks() {
	n := w.needs.Work
	text := &editor.Text{}
	read := false
	var p *page
	save := func() {
		if !read || p.waiting {
			return
		}
		written := text.String() // it can still be written on
		w.load(p, "", func() (func(), error) {
			_, err := n.SaveTasks(written)
			return func() {
				if err == nil && w.page == p {
					w.openBuild()
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Tasks", wide: true, back: w.openBuild, field: text, label: "One task after the other",
		// Enter makes a new line here, as in any longer text; a click saves.
		enter: func() { text.Insert("\n") },
		rows:  func(int) []row { return []row{push("Save the tasks", save)} }})
	w.load(p, "", func() (func(), error) {
		got, err := n.TasksText()
		return func() {
			if err == nil {
				text.Set(strings.TrimRight(got, "\n"))
				read = true
			}
		}, err
	})
}

// startJob begins a job and shows it. It reports whether there was an engine for
// it: the functions have to be told which one.
func (w *window) startJob(j job, order string, files []File, c Choice, stream func(context.Context, Choice) <-chan Event) bool {
	if c.EngineID == "" {
		w.notice = "No engine is ready for this yet."
		return false
	}
	j.with = c
	ctx, cancel := context.WithCancel(w.ctx)
	w.follow(j, order, files, &turn{cancel: cancel}, func() <-chan Event { return stream(ctx, c) })
	return true
}

func (w *window) follow(j job, order string, files []File, t *turn, stream func() <-chan Event) {
	j.title = strings.Join(strings.Fields(j.title), " ")
	k := &talk{job: &j}
	e := screen.Entry{Kind: screen.You, At: w.clock(w.now()), Text: order}
	for _, f := range files {
		e.Files = append(e.Files, f.Name)
	}
	w.add(k, e)
	w.jobs = append(w.jobs, k)
	w.closePage()
	w.look(k)
	w.begin(k, t, stream)
}

// jobEnded tells the end of a job to a user who looks at something else.
func (w *window) jobEnded(k *talk, t *turn) {
	w.askResults()
	w.askItems()
	if w.at == k {
		return
	}
	how := "has finished"
	if t.stopped || t.halted {
		how = "was stopped"
	} else if k.trouble {
		how = "has failed"
	}
	w.notice = k.job.title + " " + how + "."
}

// calls is the button in the top line for what goes on out of sight: a question
// first, else the jobs at work.
func (w *window) calls() screen.Button {
	covered := w.at != w.main || w.covers() && w.page.written()
	if covered && w.main.turn != nil && w.main.asking() != nil {
		return screen.Button{ID: numbered(pressJob, backToMain), Label: "Marshal asks"}
	}
	at, running := 0, 0
	for i, k := range w.jobs {
		if k.turn == nil || k == w.at {
			continue
		}
		if k.asking() != nil {
			return screen.Button{ID: numbered(openJob, i), Label: "A worker asks"}
		}
		at = i
		running++
	}
	o, more := w.elsewhere()
	if o.asks {
		return screen.Button{ID: elsewhereID, Label: "A question waits"}
	}
	switch running {
	case 0:
		if more {
			return screen.Button{ID: elsewhereID, Label: "At work in another conversation"}
		}
		if n := len(w.results); n == 1 {
			return screen.Button{ID: pressResult, Label: "A result waits for you"}
		} else if n > 1 {
			return screen.Button{ID: pressResult, Label: numbered("", n) + " results wait for you"}
		}
		return screen.Button{}
	case 1:
		return screen.Button{ID: numbered(openJob, at), Label: "1 at work"}
	}
	return screen.Button{ID: actions.Functions, Label: numbered("", running) + " at work"}
}

// The buttons under a job.
const (
	backToMain = iota
	stopJob
	jobResult
	tellJob
	reportJob
)

func (w *window) jobChips(k *talk) []screen.Button {
	chips := []screen.Button{{ID: numbered(pressJob, backToMain), Label: "Back to the conversation"}}
	switch {
	case k.turn != nil && w.stoppable(k) && !k.turn.stopped:
		chips = append(chips, screen.Button{ID: numbered(pressJob, stopJob), Label: "Stop this work"})
		if k.job.what == "build" && k.job.id != "" && w.needs.Work.Tell != nil {
			chips = append(chips, screen.Button{ID: numbered(pressJob, tellJob), Label: "Write to the worker"})
		}
	case k.turn == nil && k.trouble && w.possible().Report:
		chips = append(chips, screen.Button{ID: numbered(pressJob, reportJob), Label: "Report this"})
	case k.turn != nil || k.trouble:
	case k.job.what == "plan" && w.needs.Work.Build != nil:
		chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show the tasks"})
	case k.job.what != "plan" && k.job.what != "look" && w.needs.Work.Runs != nil:
		chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show the result"})
	}
	return chips
}

func (w *window) pressOnJob(i int) {
	k := w.at
	switch {
	case i == backToMain:
		w.closePage()
		w.look(w.main)
	case k.job == nil:
	case i == tellJob:
		w.openTell(k.job.id, w.closePage)
	case i == reportJob:
		w.openReport(k.failure(), w.closePage)
	case i == stopJob:
		w.stop(k)
	case k.job.what == "plan":
		w.openBuild()
	case k.job.what == "review":
		w.openRun(k.job.run, w.openFunctions)
	default:
		w.openRun(k.job.id, w.openFunctions)
	}
}

var errGone = errors.New("This work is not there any more.")
