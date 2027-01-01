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
	id        string // from its events
	what      string // "plan", "build", "review", "look", "design", "goal" or "check"; see jobResult
	run       string // of a review and of the tests: the run it looks at
	title     string
	unstarted string // why this build ended before a worker began
	task      string // of a build: the ID of the task, "" for another piece of work; "anew" of a plan that splits the tasks differently
	draft     string // what its order was in the message box, which it leaves with the beginning
	aside     bool   // it began beside an open page, which stays

	with        Choice // what it was given to
	ran         Run    // or the run that it follows, when that alone says what it was given to
	permission  string // the mode its engine went into since
	told        bool   // its events have told the ID, so it is not that of an earlier one
	mends       bool   // it brings changes together after a refused merge
	accountGone bool
	limited     bool   // it failed because a limit is used up
	found       bool   // it was begun elsewhere, and came through Work.Jobs
	asks        string // then the question that waits there now; see waits in jobs.go
	standing    string // why nobody works at it now; see pausing.go
	paused      bool   // the user has paused it
	open        bool   // its session stays open for more words; see takeover.go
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
	prepare := func(identity string) {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			var err error
			if identity != "" {
				err = n.PrepareAs(w.ctx, identity)
			} else {
				err = n.Prepare(w.ctx)
			}
			if err != nil {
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
			if b := f.Prepare; !f.Ready && b != nil {
				if f.NeedsIdentity || len(f.GitNames) > 0 {
					rows = append(rows, words(b.Does, screen.Normal, 2, width)...)
					rows = append(rows, title("Which name should Git use in this folder?"))
					if n.PrepareAs != nil {
						for _, name := range f.GitNames {
							if name.ID != "" {
								rows = append(rows, push(name.Label, func() { prepare(name.ID) }))
							}
						}
					}
					if n.PrepareWithIdentity != nil {
						rows = append(rows, push("Set name and email", func() { w.prepareIdentity(*b) }))
					} else if n.PrepareAs == nil || len(f.GitNames) == 0 {
						rows = append(rows, words("Git names are unavailable.", screen.Wrong, 2, width)...)
					}
					continue
				}
				if n.Prepare == nil {
					continue
				}
				r := push(b.Button, func() { prepare("") })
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
		var all []row
		if running := w.running(); len(running) > 1 {
			build := func(k *talk) bool { return k.job.what == "build" && k.job.told }
			all = w.pauseRows(slices.ContainsFunc(running, func(k *talk) bool { return build(k) && !k.rests() }),
				slices.ContainsFunc(running, func(k *talk) bool { return build(k) && k.job.paused }), func() {})
			all = append(all, push("Stop all work", func() { w.stopAll(nil) }))
		}
		if len(all) > 0 {
			rows = append(append(rows, gap()), all...)
		}
		more := []row{gap()}
		add := func(there bool, label string, do func()) {
			if there {
				more = append(more, item(label, "", do))
			}
		}
		add(n.Runs != nil, "All workers", func() { w.openRuns("All workers", nil) })
		add(n.Sources != nil, "What has changed", w.openSources)
		add(n.Goal != nil, "What the tasks are for", w.openGoal)
		add(n.Check != nil, "The tests of the project", w.openTests)
		add(n.Branches != nil, "Take in a branch", w.openBranches)
		add(n.Leftovers != nil, "What old work has left", w.openLeftovers)
		if len(more) > 1 {
			rows = append(rows, more...)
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
			w.openRuns("Review: whose work?", func(r Run) bool { return r.State != RunRunning && r.Branch != "" && !r.GoneOn && !r.takenUp })
		}
	case id == "deliver" && n.Runs != nil:
		return func() {
			w.openRuns("Deliver: whose work?", func(r Run) bool {
				return r.State != RunRunning && r.State != RunAccepted && r.Branch != "" && !r.GoneOn && !r.takenUp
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
		w.startJob(job{what: "plan", title: "Plan", draft: draft}, order, taken, with, func(ctx context.Context, c Choice) <-chan Event {
			return w.needs.Work.Plan(ctx, order, taken, c)
		})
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
	if t.restored() {
		t.Title = ""
	}
	name := t.Title
	if name == "" {
		name = t.Do
	}
	text := strings.Join(slices.DeleteFunc([]string{t.Title, t.Do}, func(s string) bool { return strings.TrimSpace(s) == "" }), "\n")
	w.startJob(job{what: "build", title: "Build: " + name, task: t.ID}, text, nil, with, func(ctx context.Context, c Choice) <-chan Event {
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
	var hint Advice
	if n.Advice != nil {
		w.later(func() func() {
			got, err := n.Advice()
			return func() {
				if err != nil || got.Engine == "" && got.Minutes == 0 {
					return // without it nothing is missing
				}
				if hint = got; w.page == p {
					w.moved = w.now()
				}
			}
		})
	}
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
			hasPlan := len(a.tasks) > 0
			if hasPlan && n.Replan != nil {
				rows = append(rows, push("Split it differently", w.openReplan))
			}
			if hasPlan && n.Arrange != nil {
				rows = append(rows, push("Arrange the tasks", w.openArrange))
			}
			if hasPlan {
				rows = append(rows, gap(), title("Or one of the tasks"))
			}
			for _, t := range a.tasks {
				name := t.Title
				if name == "" {
					name = t.Do
				} else if t.Do != "" && t.Do != t.Title {
					name += " – " + oneLine(t.Do)
				}
				r := item(name, "", func() { w.build(t, with) })
				if r.side = remove(t); r.side != nil {
					r.Side.Label = "Remove"
				}
				rows = append(rows, r)
				rows = append(rows, words(a.words(t.ID), screen.Quiet, 2, width)...)
			}
			if len(a.orders) > 0 {
				rows = append(rows, gap(), title("Orders waiting for a place"))
			}
			for _, t := range a.orders {
				rows = append(rows, words(t.Do, screen.Normal, 0, width)...)
				rows = append(rows, words(t.Title, screen.Quiet, 0, width)...)
				r := item("Try again", "", func() {
					if !p.waiting {
						w.build(t, with)
					}
				})
				if r.side = remove(t); r.side != nil {
					r.Side.Label = "Remove"
				}
				rows = append(rows, r)
			}
			return append(rows, w.adviceRows(hint, with, width)...) // it comes last, so that it moves no task
		}})
	if n.Tasks != nil {
		w.load(p, "", func() (func(), error) {
			got, err := w.readArranged()
			return func() { a = got }, err
		})
		p.sheet.again = func() func() (func(), error) {
			return func() (func(), error) {
				got, err := w.readArranged()
				return func() { a = got }, err
			}
		}
	}
}

// adviceRows are what earlier workers suggest, each with the click that follows it.
func (w *window) adviceRows(a Advice, with *pick, width int) []row {
	var rows []row
	if a.Engine != "" {
		rows = append(rows, words(a.EngineWhy, screen.Quiet, 0, width)...)
		if e := w.engine(a.Engine); e.ID != "" && with.now(w).EngineID != e.ID {
			rows = append(rows, push("Choose "+e.Name, func() {
				with.choice, with.touched, w.moved = Choice{EngineID: e.ID}, true, w.now()
			}))
		}
	}
	if a.Minutes > 0 {
		rows = append(rows, words(a.MinutesWhy, screen.Quiet, 0, width)...)
		if w.needs.Settings.List != nil {
			rows = append(rows, push("Open the settings", w.openSettings))
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return append([]row{gap(), title("What earlier workers suggest")}, rows...)
}

// openTasks lets the user change the task list as plain text.
func (w *window) openTasks() {
	n := w.needs.Work
	text := &editor.Text{}
	read := false
	var revision string
	var p *page
	save := func() {
		if !read || p.waiting {
			return
		}
		written := text.String() // it can still be written on
		w.load(p, "", func() (func(), error) {
			_, err := n.SaveTasks(written, revision)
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
		got, seen, err := n.TasksText()
		return func() {
			if err == nil {
				text.Set(strings.TrimRight(got, "\n"))
				revision, read = seen, true
			}
		}, err
	})
}

// beginJob is startJob for what needs no engine, or has one already.
func (w *window) beginJob(j job, order string, files []File, stream func(context.Context) <-chan Event) {
	ctx, cancel := context.WithCancel(w.ctx)
	w.follow(j, order, files, &turn{cancel: cancel}, func() <-chan Event { return stream(ctx) })
}

func (w *window) follow(j job, order string, files []File, t *turn, stream func() <-chan Event) {
	j.title = oneLine(j.title)
	k := &talk{job: &j}
	e := screen.Entry{Kind: screen.You, At: w.clock(w.now()), Text: order}
	for _, f := range files {
		e.Files = append(e.Files, f.Name)
	}
	w.add(k, e)
	// Retire just the selected attempt once the retry has an engine.
	if j.what == "build" && j.task != "" {
		w.jobs = slices.DeleteFunc(w.jobs, func(old *talk) bool {
			return old.turn == nil && old.job.retryID() == j.task
		})
	}
	w.jobs = append(w.jobs, k)
	if !j.aside {
		w.closePage()
		w.look(k)
	}
	w.begin(k, t, stream)
}

// jobEnded tells the end of a job to a user who looks at something else.
func (w *window) jobEnded(k *talk, t *turn) {
	w.askResults()
	w.askItems()
	w.askLimits()
	if w.at == k {
		return
	}
	if k.job.what == "design" && !k.trouble && !t.stopped && !t.halted {
		w.showDesign(k.entries[0].Text) // the order
	}
	if k.job.unstarted != "" {
		why := k.job.unstarted
		if len(why) > w.cols-4 {
			switch why {
			case "You stopped this order, so nothing was started.":
				why = "Stopped. Nothing started."
			case "You left this order for later, so nothing was started.":
				why = "Left for later. Nothing started."
			}
		}
		w.notice = why
		if len(why)+len(" · Build: ") < w.cols-4 {
			w.notice += between + k.job.title
		}
		return
	}
	how := "has finished"
	if k.job.what == "check" {
		how = "have ended" // that does not say that they passed
	}
	if t.stopped || t.halted {
		how = "was stopped"
		if k.job.what == "check" {
			how = "were stopped"
		}
	} else if k.trouble && k.job.accountGone {
		how = "needs another account"
	} else if k.trouble && k.job.limited {
		how = "has met a limit and waits for your word"
	} else if k.trouble {
		how = "has failed"
		if k.job.what == "check" {
			how = "could not be run"
		}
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
		if w.waits(k) {
			return screen.Button{ID: numbered(openJob, i), Label: "A worker asks"}
		}
		if k.rests() {
			continue
		}
		at = i
		running++
	}
	o, more := w.elsewhere()
	if o.asks {
		return screen.Button{ID: elsewhereID, Label: "A question waits"}
	}
	if slices.ContainsFunc(w.results, Run.met) { // that work stands still, whatever else goes on
		return w.resultsButton()
	}
	switch running {
	case 0:
		if more {
			return screen.Button{ID: elsewhereID, Label: "At work in another conversation"}
		}
		if b := w.resultsButton(); b.ID != "" {
			return b
		}
		return w.restingButton()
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
	pauseJob
	finishJob
	retryJob
)

func (w *window) jobChips(k *talk) []screen.Button {
	chips := []screen.Button{{ID: numbered(pressJob, backToMain), Label: "Back to the conversation"}}
	switch {
	case k.turn != nil && w.stoppable(k) && !k.turn.stopped:
		chips = append(chips, screen.Button{ID: numbered(pressJob, stopJob), Label: "Stop this work"})
		if k.job.what == "build" && k.job.id != "" && w.needs.Work.Tell != nil {
			chips = append(chips, screen.Button{ID: numbered(pressJob, tellJob), Label: "Write to the worker"})
		}
		if k.job.open && k.job.told && w.needs.Work.LetFinish != nil {
			chips = append(chips, screen.Button{ID: numbered(pressJob, finishJob), Label: "Let it finish"})
		}
		if k.job.what == "build" && k.job.told && w.pausable(k.job.paused) && (k.job.paused || k.asking() == nil) {
			label := "Pause it"
			if k.job.paused {
				label = "Let it go on"
			}
			chips = append(chips, screen.Button{ID: numbered(pressJob, pauseJob), Label: label})
		}
	case k.turn == nil && k.job.unstarted != "":
		if w.needs.Work.Build != nil {
			if strings.HasPrefix(k.job.retryID(), placePrefix) {
				chips = append(chips, screen.Button{ID: numbered(pressJob, retryJob), Label: "Try again"})
			} else {
				chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show the tasks"})
			}
		}
	case k.turn == nil && k.trouble && k.job.what == "build" && w.needs.Work.Runs != nil &&
		(k.job.accountGone || slices.ContainsFunc(w.results, func(r Run) bool { return r.ID == k.job.id && r.AccountGone })):
		chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Choose another account"})
	case k.turn == nil && k.trouble && k.job.limited && k.job.what == "build" && w.needs.Work.Runs != nil:
		chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Wait for the limit, or go on with another engine"})
	case k.turn == nil && k.trouble && !k.job.limited && w.possible().Report:
		chips = append(chips, screen.Button{ID: numbered(pressJob, reportJob), Label: "Report this"})
	case k.turn != nil || k.trouble:
	case k.job.what == "plan" && w.needs.Work.Build != nil:
		chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show the tasks"})
	case k.job.what == "design" || k.job.what == "goal":
		if w.needs.Work.Goal != nil {
			label := "Show the design"
			if k.job.what == "goal" {
				label = "Show the review"
			}
			chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: label})
		}
	case k.job.what == "check" && k.job.run == "":
		if w.needs.Work.Check != nil {
			chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show how they ended"})
		}
	case k.job.what == "look":
		if w.needs.Work.OwnReviews != nil && w.needs.Work.Sources != nil {
			chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show the review"})
		}
	case k.job.what != "plan" && w.needs.Work.Runs != nil:
		chips = append(chips, screen.Button{ID: numbered(pressJob, jobResult), Label: "Show the result"})
	}
	return chips
}

// A watched job tells only its title, not whether it came from a plan.
func (j *job) retryID() string {
	if j.unstarted == "" || j.found {
		return ""
	}
	if j.task != "" && !strings.HasPrefix(j.task, placePrefix) {
		return j.task
	}
	// A free order gets a new key each time it waits for a place.
	if j.id != "" {
		return placePrefix + j.id
	}
	return ""
}

func (w *window) pressOnJob(i int) {
	k := w.at
	switch {
	case i == backToMain:
		w.closePage()
		w.look(w.main)
	case k.job == nil:
	case i == retryJob:
		if id := k.job.retryID(); k.turn == nil && strings.HasPrefix(id, placePrefix) {
			w.build(Task{ID: id, Do: k.entries[0].Text}, &pick{choice: k.job.with})
		}
	case i == tellJob:
		w.openTell(k.job.id, w.closePage)
	case i == reportJob:
		w.openReport(k.failure(), w.closePage)
	case i == stopJob:
		w.stop(k)
	case i == pauseJob:
		w.setPaused(k.job.id, !k.job.paused, func() {})
	case i == finishJob:
		w.letFinish(k.job.id, func() {})
	case k.job.what == "look":
		w.showOwnReview(k.job.run)
	case k.job.what == "plan" || k.job.unstarted != "":
		w.openBuild()
	case k.job.what == "design", k.job.what == "goal":
		w.openGoal()
	case k.job.what == "check" && k.job.run == "":
		w.openTests()
	case k.job.what == "review", k.job.what == "check":
		w.openRun(k.job.run, w.openFunctions)
	default:
		w.openRun(k.job.id, w.openFunctions)
	}
}

var errGone = errors.New("This work is not there any more.")

// prepareIdentity keeps both commit fields visible while either is edited.
func (w *window) prepareIdentity(b Preparation) {
	name, email := &editor.Text{}, &editor.Text{}
	var edit func(bool)
	edit = func(address bool) {
		field, other, label, swap := name, email, "Name for Git", "Email address"
		if address {
			field, other, label, swap = email, name, swap, label
		}
		var p *page
		submit := func() {
			if p.waiting {
				return
			}
			who, where := oneLine(name.String()), oneLine(email.String())
			if who == "" || where == "" {
				w.notice = "A name and email are required."
				return
			}
			w.load(p, "", func() (func(), error) {
				err := w.needs.Work.PrepareWithIdentity(w.ctx, who, where)
				return func() {
					if err == nil && w.page == p {
						w.openFunctions()
					}
				}, err
			})
		}
		change := func() {
			if !p.waiting {
				edit(!address)
			}
		}
		p = w.openSheet(&sheet{title: "Git identity", back: w.openFunctions, field: field, label: label, enter: change, rows: func(width int) []row {
			rows := words(b.Does, screen.Normal, 0, width)
			rows = append(rows, words("Anyone who sees the commit can see this name and email.", screen.Quiet, 0, width)...)
			return append(rows, item(swap, oneLine(other.String()), change), push(b.Button, submit))
		}})
	}
	edit(false)
}
