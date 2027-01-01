package tasks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Page keeps the jobs of this window and what was read last of the tasks and the
// runs.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	leads   func() With             // the engine of the open conversation
	modes   func() map[string]Modes // by engine
	moved   func() bool             // looks at Settings again, and reports whether modes is another now
	talk    func() string           // the open conversation; empty before its first message
	after   func()
	limited func(engine string)
	paths   FindFiles
	running sync.WaitGroup

	buildStart     sync.Mutex // check and register a build in one press
	mu             sync.Mutex
	next           int
	jobs           []*job // the newest first
	functions      []Function
	tasks          []Task
	taken          map[string]bool // restored orders retried or removed while a reading may still list them
	runs           []Run
	queued         map[string]time.Time // original request times of runs seen waiting
	trouble        string
	loaded         bool
	loading, again bool
	version        int  // grows with every reading
	looking        bool // whether own is being read by itself
	busy           map[string]bool
	refused        map[string]*refusal  // by run, why its work could not be taken in
	resent         map[string]time.Time // by run, the Still for which its work was sent again
	counted        map[string]count     // by run, what an Accept takes in with its connection
	own            []OwnChanges
	reviews        []OwnReview
	usual          map[string]With // by kind, what works when nothing was chosen, as it was read last
	goal           *Goal
	check          *Check // the last tests of the user's branch
	command        string // what those tests are
	advice         Advice
	shown          string // the conversation for which own was read
	following      map[string]bool
	stand          string // the words of what was read last
}

// New makes the page. leads names the engine that is used when none was chosen.
func New(needs Needs, leads func() With) *Page {
	return &Page{needs: needs, leads: leads, changed: func() {}, after: func() {}, limited: func(string) {}, busy: map[string]bool{}, resent: map[string]time.Time{}, refused: map[string]*refusal{},
		talk: func() string { return "" }, modes: func() map[string]Modes { return nil }, moved: func() bool { return false }, following: map[string]bool{}}
}

// FindFiles finds files of the project by a piece of their path.
type FindFiles = func(ctx context.Context, text string) (paths []string, more bool, err error)

// Paths names who finds the files that a task can keep to. Nil: none are offered.
func (p *Page) Paths(find FindFiles) { p.paths = find }

// Conversation names who knows the open conversation. Call it before Begin.
func (p *Page) Conversation(id func() string) { p.talk = id }

// Modes names who knows the permission modes of the engines, and who looks whether another
// window has changed them in Settings. Call it before Begin.
func (p *Page) Modes(all func() map[string]Modes, moved func() bool) { p.modes, p.moved = all, moved }

// AfterJob is called at the end of every job.
func (p *Page) AfterJob(call func()) { p.after = call }

// AtLimit names what is called when a worker has met a limit of an engine. Call it before
// Begin.
func (p *Page) AtLimit(call func(engine string)) { p.limited = call }

// Begin reads what there is.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	p.Again()
	if p.needs.Jobs != nil || p.needs.OwnIn != nil || p.needs.Runs != nil || p.needs.Tasks != nil {
		p.running.Add(1)
		go p.look()
	}
}

// Wait returns when every job has ended.
func (p *Page) Wait() { p.running.Wait() }

func (p *Page) ready() bool { return p.needs.Functions != nil || p.needs.Runs != nil }

// Again reads the functions, the tasks and the runs beside the page. One reading
// runs at a time.
func (p *Page) Again() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ready() || p.ctx.Err() != nil {
		return
	}
	if p.loading {
		p.again = true
		return
	}
	p.loading = true
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		for more := true; more; {
			p.read()
			p.mu.Lock()
			more = p.again && p.ctx.Err() == nil
			p.again, p.loading = false, more
			p.mu.Unlock()
			p.changed()
		}
	}()
}

func (p *Page) read() {
	p.mu.Lock()
	refused := maps.Clone(p.refused) // what is refused from now on is newer than this reading
	p.mu.Unlock()
	var functions []Function
	var tasks []Task
	var runs []Run
	var failed error
	if p.needs.Functions != nil {
		functions = p.needs.Functions(p.ctx)
	}
	if p.needs.Tasks != nil {
		tasks, failed = p.needs.Tasks()
	}
	if p.needs.Runs != nil {
		var err error
		runs, err = p.needs.Runs()
		failed = errors.Join(failed, err)
	}
	var own []OwnChanges
	talk := p.talk()
	if p.needs.OwnIn != nil {
		var err error
		own, err = p.needs.OwnIn(p.ctx, talk)
		failed = errors.Join(failed, err)
	}
	var reviews []OwnReview
	if p.needs.OwnReviews != nil {
		var err error
		reviews, err = p.needs.OwnReviews()
		failed = errors.Join(failed, err)
	}
	var goal *Goal
	if p.needs.Goal != nil {
		g, err := p.needs.Goal()
		failed = errors.Join(failed, err)
		goal = &g
	}
	var check *Check
	if p.needs.LastCheck != nil {
		var err error
		check, err = p.needs.LastCheck()
		failed = errors.Join(failed, err)
	}
	command := ""
	if p.needs.CheckCommand != nil {
		command = p.needs.CheckCommand()
	}
	var advice Advice
	if p.needs.Advice != nil {
		var err error
		advice, err = p.needs.Advice()
		failed = errors.Join(failed, err)
	}
	usual := map[string]With{}
	for _, what := range []string{"plan", "build", "review", "design"} {
		usual[what] = p.standard(what)
	}
	now := stand{runs: runs, tasks: tasks}
	if goal != nil {
		now.goal = *goal
	}
	words := now.words()
	counted := p.count(runs)
	slices.SortStableFunc(runs, func(a, b Run) int { return b.Started.Compare(a.Started) })
	var met []Run
	p.mu.Lock()
	// Started changes from request time to work time on admission.
	// Keep only waits observed here, for as long as the run is listed.
	queued := make(map[string]time.Time)
	for _, r := range runs {
		if since, ok := p.queued[r.ID]; ok {
			queued[r.ID] = since
		} else if r.State == RunRunning && r.Waits != "" && !r.Paused && !r.Started.IsZero() {
			queued[r.ID] = r.Started
		}
		known := slices.ContainsFunc(p.runs, func(k Run) bool { return k.ID == r.ID && k.State == r.State })
		if p.loaded && !known && r.State == RunFailed && r.Limit != nil {
			met = append(met, r)
		}
	}
	for _, r := range runs {
		if why := refused[r.ID]; why != nil && why == p.refused[r.ID] && why.settled(r) {
			delete(p.refused, r.ID)
		}
	}
	for id, since := range p.resent {
		if !slices.ContainsFunc(runs, func(r Run) bool { return r.ID == id && r.Still.Equal(since) }) {
			delete(p.resent, id)
		}
	}
	p.queued, p.counted = queued, counted
	p.functions, p.tasks, p.runs, p.own, p.usual, p.loaded = functions, tasks, runs, own, usual, true
	p.goal, p.check, p.command, p.shown, p.reviews, p.stand = goal, check, command, talk, reviews, words
	p.advice, p.trouble = advice, ""
	if failed != nil {
		p.trouble = strings.ReplaceAll(failed.Error(), "\n", " ")
	}
	p.version++
	var unseen []Run
	for _, r := range runs {
		if r.State == RunRunning && !slices.ContainsFunc(p.jobs, func(j *job) bool { return j.run == r.ID && j.state == "running" }) {
			unseen = append(unseen, r)
		}
	}
	p.mu.Unlock()
	for _, r := range unseen {
		p.watch(r)
	}
	for _, r := range met {
		p.limited(cmp.Or(r.Limit.Engine, r.Engine))
	}
	p.jobsNow()
}

// watch follows a run that another window has started.
func (p *Page) watch(r Run) {
	p.follow(r.ID, &job{kind: "build", title: name(r.Task), with: With{Engine: r.Engine, Model: r.Model, Effort: r.Effort, Mode: r.Mode.ID}, mode: r.Mode.Name, run: r.ID, started: r.Started})
}

func name(t Task) string {
	if t.Title != "" {
		return t.Title
	}
	first, _, _ := strings.Cut(strings.TrimSpace(t.Do), "\n")
	if short := []rune(first); len(short) > 80 {
		return string(short[:79]) + "…"
	}
	return first
}

// start follows a job to its end, whatever page is open meanwhile.
func (p *Page) start(j *job, open func(context.Context) <-chan Event) {
	if j.real == "" && j.from == "" { // the engine has not told its mode yet
		of := p.modes()[j.with.Engine]
		j.mode = of.name(cmp.Or(j.with.Mode, of.Now))
	}
	ctx := p.ctx
	if j.cancel == nil {
		ctx, j.cancel = context.WithCancel(p.ctx)
	}
	p.mu.Lock()
	p.next++
	j.id, j.state = "job-"+strconv.Itoa(p.next), "running"
	if j.started.IsZero() {
		j.started = time.Now()
	}
	p.jobs = append([]*job{j}, p.jobs...)
	for i := len(p.jobs) - 1; i >= 0 && len(p.jobs) > jobsKept; i-- {
		if p.jobs[i].state != "running" && !p.jobs[i].savedOrder() {
			p.jobs = slices.Delete(p.jobs, i, i+1)
		}
	}
	p.running.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.running.Done()
		defer j.cancel()
		named := j.run != ""
		for e := range open(ctx) {
			p.mu.Lock()
			p.next++
			j.take(e, "ask-"+strconv.Itoa(p.next))
			// Its run says whether it has begun: a build can ask for that first.
			moves := e.Kind != "" && e.Kind != Progress && !p.still(j).IsZero() // it did stand still
			fresh := !named && j.run != "" || e.Kind == Asked && j.kind == "build" && len(j.steps) == 0
			p.mu.Unlock()
			p.changed()
			if fresh || moves {
				named = named || fresh
				p.Again()
			}
		}
		p.mu.Lock()
		if j.state == "running" {
			if j.stopping || p.ctx.Err() != nil {
				j.end("stopped")
			} else {
				j.failure = "It ended before it was done."
				j.end("failed")
			}
		}
		p.mu.Unlock()
		p.changed()
		p.Again()
		p.after()
	}()
	p.changed()
}

// Running is how many jobs are on their way, and whether one waits for the user.
func (p *Page) Running() (jobs int, asks bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, j := range p.jobs {
		if j.state == "running" {
			jobs++
			asks = asks || j.question != nil
		}
	}
	return jobs, asks
}

// waits is why nobody works at a job now: it is not allowed yet, has no free place, or the
// user has paused it. It is empty for one that works, also when that asks something. It
// needs mu.
func (p *Page) waits(j *job) string {
	if j.state != "running" || j.kind != "build" || j.run == "" {
		return ""
	}
	at := slices.IndexFunc(p.runs, func(r Run) bool { return r.ID == j.run })
	if at < 0 {
		return ""
	}
	if p.runs[at].Paused {
		return cmp.Or(p.runs[at].Waits, "You have paused it. It goes on when you say so.")
	}
	if len(j.steps) > 0 || j.text != "" {
		return "" // it has begun
	}
	return p.runs[at].Waits
}

// Working is how many workers are active, excluding test commands.
func (p *Page) Working() (jobs int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, j := range p.jobs {
		if j.kind != "check" && j.state == "running" && p.waits(j) == "" {
			jobs++
		}
	}
	return jobs
}

// A build job may have been registered long before the worker began.
// The latest run supplies its clock, including for work ordered in chat.
func (p *Page) started(j *job) time.Time {
	if j.kind == "build" && j.run != "" {
		for _, r := range p.runs {
			if r.ID == j.run && !r.Started.IsZero() {
				return r.Started
			}
		}
	}
	return j.started
}

// Lanes are the engines that build or review now, and what.
func (p *Page) Lanes(now time.Time) []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []any{}
	for _, j := range p.jobs {
		if j.state == "running" && (j.kind == "build" || j.kind == "review") && p.waits(j) == "" {
			out = append(out, map[string]any{"name": j.id, "provider": j.with.Engine, "model": j.with.Model, "effort": j.with.Effort, "task": j.title,
				"run": j.run, "reviewing": j.kind == "review", "elapsedSec": max(0, int(now.Sub(p.started(j)).Seconds()))})
		}
	}
	return out
}

// Frame is what the page draws. Reports, reviews and changes are read on their own.
func (p *Page) Frame() any {
	leads, modes := p.leads(), p.modes()
	p.mu.Lock()
	defer p.mu.Unlock()
	tasks := slices.DeleteFunc(append([]Task{}, p.tasks...), func(t Task) bool { return p.taken[t.ID] })
	jobs, runs := []any{}, []any{}
	for _, j := range p.jobs {
		row := j.draw(p.started(j))
		if j.kind == "build" && j.state == "running" {
			for _, r := range p.runs {
				if r.ID == j.run && r.State == RunRunning && r.Tree != nil && r.Tree.Fixing {
					row["fixing"] = "Sent back to be fixed: " + r.Tree.First
					break
				}
			}
		}
		if why := p.waits(j); why != "" {
			row["waits"] = why
		} else if since := p.still(j); !since.IsZero() {
			row["still"] = since
		}
		jobs = append(jobs, row)
	}
	for _, r := range p.runs {
		row := map[string]any{"id": r.ID, "decision": r.Decision, "joining": r.Joining, "task": r.Task.ID, "do": r.Task.Do, "title": name(r.Task), "engine": r.Engine, "model": r.Model, "state": r.State, "unbuilt": r.unbuilt(),
			"why": r.Why, "button": r.Button, "started": r.Started, "branch": r.Branch, "into": r.Into,
			"reviewed": r.Review != nil, "busy": p.busy[r.ID] || p.ends(r),
			"effort": r.Effort, "tokensIn": r.TokensIn, "tokensOut": r.TokensOut, "added": r.Added, "removed": r.Removed, "refused": p.refusedAs(r), "unsettled": p.refused[r.ID] != nil, "inWay": len(r.InTheWay) > 0, "myFiles": append([]string{}, r.InTheWay...),
			"files": r.Files, "mode": r.Mode.Name, "empty": r.Empty, "next": r.Next, "yours": p.waitsForWord(r), "held": p.held(r), "cut": p.cut(r), "later": p.replaced(r), "conflict": append([]string{}, r.Conflict...), "follow": r.Follow,
			"brought": r.Brought, "reviewWhy": r.ReviewWhy, "waits": r.Waits, "talk": r.Talk, "paused": r.Paused, "reopens": r.Reopens, "reviewing": r.Reviewing}
		if since, ok := p.queued[r.ID]; ok {
			row["queued"] = since
		}
		if p.waitsForWord(r) {
			row["sentBack"], row["repaired"] = r.sentBack(), r.afterRepair() != ""
		}
		row["whyFirst"] = p.whyFirst(r)
		if first := p.asksFirst(r); first != "" {
			row["asksFirst"] = first
		}
		if r.Connected != "" && !r.Joining { // until then they are of an earlier try
			row["connected"], row["unconnected"] = r.Connected, r.unconnected()
		}
		if r.Tree != nil {
			row["tree"] = r.Tree
		}
		if r.Tree != nil && r.Tree.Refused {
			row["breaks"] = r.Tree.breaks()
		} else if r.CanUndoJoin && p.needs.UndoJoin != nil {
			row["canUndoJoin"], row["join"] = true, r.Join
		} else if !r.CanUndoJoin && r.needsConnection() && p.needs.JoinBranch != nil {
			row["join"], row["joinID"] = r.Join, r.JoinID
		}
		if r.AccountGone {
			row["accountGone"] = true
			row["accounts"] = append([]Account{}, r.Accounts...)
		} else if l := r.Limit; l != nil {
			limit := map[string]any{"engine": l.Engine, "model": l.Model}
			if limit["engine"] == "" {
				limit["engine"] = r.Engine
			}
			if !l.Until.IsZero() {
				limit["until"] = l.Until
			}
			limit["accounts"] = append([]Account{}, r.Accounts...)
			row["limit"] = limit
		}
		if r.Check != nil {
			row["check"] = r.Check.State
		}
		if !r.Ended.IsZero() {
			row["ended"] = r.Ended
		}
		if len(r.Dropped) > 0 {
			row["dropped"] = len(r.Dropped)
		}
		if r.Review != nil {
			row["findings"] = len(r.Review.Findings)
			if p.waitsForWord(r) {
				row["issues"] = r.Review.Findings
			}
		}
		runs = append(runs, row)
	}
	usual := map[string]any{}
	for what, w := range p.usual {
		if w.Engine == "" {
			w = leads // as unchosen
		}
		usual[what] = map[string]any{"engine": w.Engine, "model": w.Model, "effort": w.Effort}
	}
	n := p.needs
	return map[string]any{
		"ownReviews": p.keptReviews(),
		"goal":       p.goal, "check": p.check, "command": p.command, "advice": p.advice,
		"own": append([]OwnChanges{}, p.own...), "usual": usual, "modes": modes,
		"ready": p.ready(), "loaded": p.loaded, "trouble": p.trouble, "version": p.version,
		"functions": append([]Function{}, p.functions...), "tasks": tasks, "runs": runs, "jobs": jobs,
		"can": map[string]bool{"plan": n.Plan != nil, "build": n.Build != nil, "review": n.Review != nil, "diff": n.Diff != nil,
			"accept": n.Accept != nil, "decline": n.Decline != nil, "settle": n.Settle != nil && n.Accept != nil, "prepare": n.Prepare != nil, "prepareAs": n.PrepareAs != nil, "text": n.TasksText != nil && n.SaveTasks != nil,
			"fixtree": n.FixTree != nil, "goon": n.GoOn != nil, "goonafter": n.GoOnAfter != nil, "tell": n.TellJob != nil, "change": n.ChangePlan != nil, "remove": n.RemoveTask != nil, "arrange": n.Arrange != nil, "find": p.paths != nil, "drift": n.Drift != nil, "own": n.OwnDiff != nil, "reviewown": n.ReviewOwn != nil,
			"check": n.Check != nil, "steps": n.Steps != nil, "add": n.AddTask != nil, "words": n.ChangeTask != nil, "talk": n.Talk != nil, "pause": n.Pause != nil, "sendagain": n.SendAgain != nil, "pauseall": n.PauseAll != nil, "reopen": n.Reopen != nil,
			"notes": n.SaveNotes != nil, "forget": n.ForgetGoal != nil, "design": n.Design != nil, "reviewplan": n.ReviewPlan != nil,
			"leftovers": n.Leftovers != nil && n.RemoveLeftovers != nil, "bring": n.Branches != nil && n.Bring != nil},
	}
}

// Read answers one run with its report, its review and its changes, the
// tasks as one text, how far a run departs from the map, or changes outside a run.
func (p *Page) Read(ask func(string) string) any {
	if ask("what") == "text" {
		if p.needs.TasksText == nil {
			return refused(errors.New("This is not offered here."))
		}
		text, revision, err := p.needs.TasksText()
		if err != nil {
			return refused(err)
		}
		return map[string]any{"status": "done", "text": text, "revision": revision}
	}
	if ask("what") == "files" {
		if p.paths == nil {
			return refused(errors.New("This is not offered here."))
		}
		found, more, err := p.paths(p.ctx, ask("text"))
		if err != nil {
			return refused(err)
		}
		return map[string]any{"status": "done", "files": append([]string{}, found...), "more": more}
	}
	if what := ask("what"); what == "steps" || what == "leftovers" || what == "branches" {
		return p.more(what, ask("run"))
	}
	if ask("what") == "own" {
		p.lookAtOwn()
		return done()
	}
	if id := ask("own"); id != "" {
		if p.needs.OwnDiff == nil {
			return refused(errors.New("This is not offered here."))
		}
		diff, err := p.needs.OwnDiff(p.ctx, id)
		if err != nil {
			return refused(err)
		}
		return map[string]any{"status": "done", "diff": diff}
	}
	id := ask("run")
	if ask("what") == "drift" {
		if p.needs.Drift == nil {
			return refused(errors.New("This is not offered here."))
		}
		found, compared, err := p.needs.Drift(p.ctx, id)
		if err != nil {
			return refused(err)
		}
		return map[string]any{"status": "done", "compared": compared, "departures": append([]Departure{}, found...)}
	}
	p.mu.Lock()
	at := slices.IndexFunc(p.runs, func(r Run) bool { return r.ID == id })
	var run Run
	if at >= 0 {
		run = p.runs[at]
	}
	p.mu.Unlock()
	if at < 0 {
		return refused(errors.New("This run is not here any more."))
	}
	if run.Joining {
		run.Connected = ""
	}
	out := map[string]any{"status": "done", "run": run, "unconnected": run.unconnected()}
	if p.needs.Diff != nil {
		diff, err := p.needs.Diff(p.ctx, id)
		if err != nil {
			out["trouble"] = err.Error()
		} else {
			out["diff"] = diff
		}
	}
	return out
}

type request struct {
	Previous     string `json:"previous"` // the job whose retry was pressed
	Decision     string `json:"decision"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	Conversation string `json:"conversation"`
	Revision     string `json:"revision"`
	ID           string `json:"id"` // of a run, a task or a job
	Text         string `json:"text"`
	Question     string `json:"question"`
	Choice       string `json:"choice"`
	Engine       string `json:"engine"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Mode         string `json:"mode"`
	Account      string `json:"account"`  // one of Run.Accounts
	Findings     bool   `json:"findings"` // what the reviewer found goes with the words
	treeRepair   bool
	Repair       bool `json:"repair"` // why the work could not be merged goes with them

	After []string `json:"after"`
	Files []string `json:"files"`

	Title        string   `json:"title"`
	Done         string   `json:"done"`
	On           bool     `json:"on"`
	Requirements string   `json:"requirements"`
	Design       string   `json:"design"`
	IDs          []string `json:"ids"`
	Branches     bool     `json:"branches"`
	Lose         bool     `json:"lose"`
}

func (q request) with() With { return With{q.Engine, q.Model, q.Effort, q.Mode, q.Account} }

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q request
	if json.Unmarshal(body, &q) != nil {
		return refused(errors.New("The request could not be read."))
	}
	with := q.with()
	if with.Engine == "" {
		with = p.unchosen(whatIs[action])
	}
	of := p.modes()[with.Engine]
	if with.Mode != "" && len(of.Options) > 0 && of.name(with.Mode) == "" {
		return refused(errors.New("This permission mode is not offered now. Choose another one."))
	}
	with.Mode = cmp.Or(with.Mode, of.Set)
	n := p.needs
	if answer, known := p.beside(action, q); known {
		return answer
	}
	switch {
	case action == "reload":
		p.Again()
		return done()
	case action == "undojoin" && n.UndoJoin != nil:
		err := n.UndoJoin(p.ctx, q.ID, q.Decision)
		p.Again()
		return outcome(err)
	case action == "joinbranch" && n.JoinBranch != nil:
		err := n.JoinBranch(p.ctx, q.ID, q.Question, q.Decision, q.On)
		p.Again()
		return outcome(err)
	case action == "prepareAs" && n.PrepareAs != nil:
		name, email := strings.TrimSpace(q.Name), strings.TrimSpace(q.Email)
		if name == "" || email == "" {
			return refused(errors.New("Git needs both a name and an email address."))
		}
		p.mu.Lock()
		offered := slices.ContainsFunc(p.functions, func(f Function) bool {
			return !f.Ready && f.Prepare != nil && f.Prepare.NeedsIdentity && f.Prepare.Button == q.ID && f.Prepare.Does == q.Text
		})
		p.mu.Unlock()
		if !offered {
			return refused(errors.New("The folder has changed. Look at Tasks again."))
		}
		err := n.PrepareAs(p.ctx, name, email)
		p.Again()
		return outcome(err)
	case action == "prepare" && n.Prepare != nil:
		err := n.Prepare(p.ctx)
		p.Again()
		return outcome(err)
	case action == "text" && n.SaveTasks != nil:
		if q.Revision == "" {
			return refused(errors.New("Open the plan again before saving."))
		}
		_, err := n.SaveTasks(q.Text, q.Revision)
		p.Again()
		return outcome(err)
	case action == "stop":
		return p.stop(q.ID)
	case action == "stopall":
		return p.stopAll()
	case action == "tell" && n.TellJob != nil:
		return p.tell(q.ID, q.Text)
	case action == "remove" && n.RemoveTask != nil:
		if strings.HasPrefix(q.ID, "place:") {
			p.buildStart.Lock()
			defer p.buildStart.Unlock()
			_, ok := p.task(q.ID)
			if !ok {
				return refused(errors.New("This order is no longer waiting. Look at Tasks again."))
			}
			err := n.RemoveTask(q.ID)
			if err == nil {
				p.takeOrder(q.ID)
			}
			p.Again()
			return outcome(err)
		}
		if p.underway("build", q.ID) {
			return refused(errors.New("A worker is building this task. Stop it first."))
		}
		err := n.RemoveTask(q.ID)
		p.Again()
		return outcome(err)
	case action == "arrange" && n.Arrange != nil:
		return p.arrange(q)
	case action == "answer":
		return p.answer(q)
	case action == "accept" && n.Accept != nil:
		return p.deliver(q.ID, func(ctx context.Context, run string) (Delivery, error) {
			return n.Accept(ctx, run, q.Conversation, q.Decision)
		})
	case action == "decline" && n.Decline != nil:
		return p.deliver(q.ID, func(ctx context.Context, run string) (Delivery, error) {
			return n.Decline(ctx, run, q.Decision)
		})
	case action == "settle" && n.Settle != nil && n.Accept != nil:
		return p.settle(q.ID, q.Conversation, q.Decision, q.Files, q.On)
	}
	if p.ctx.Err() != nil {
		return refused(errors.New("Marshal is closing."))
	}
	if action == "check" && n.Check != nil {
		return p.test(q.ID)
	}
	if with.Engine == "" {
		return refused(errors.New("No engine is known yet. Wait a moment, then press again."))
	}
	text := strings.TrimSpace(q.Text)
	switch {
	case action == "plan" && n.Plan != nil:
		if text == "" {
			return refused(errors.New("Write first what is to be planned."))
		}
		if p.underway("plan", "") {
			return refused(errors.New("A plan is being made already."))
		}
		p.start(&job{kind: "plan", retry: action, order: q.Text, title: name(Task{Do: text}), with: with},
			func(ctx context.Context) <-chan Event { return n.Plan(ctx, q.Text, nil, with) })
	case action == "build" && n.Build != nil:
		p.buildStart.Lock()
		defer p.buildStart.Unlock()
		task := Task{Do: q.Text}
		if q.ID != "" {
			if p.underway("build", q.ID) {
				return refused(errors.New("A worker is building this task already."))
			}
			var ok bool
			task, ok = p.task(q.ID)
			if !ok {
				if strings.HasPrefix(q.ID, "place:") {
					return refused(errors.New("This order is no longer waiting. Look at Tasks again."))
				}
				return refused(errors.New("This task is not in the plan any more."))
			}
		} else if text == "" {
			return refused(errors.New("Write first what is to be built."))
		}
		// Retire only the row whose button was pressed. Two identical orders
		// can have different answers. buildStart serializes competing clicks.
		if q.Previous != "" {
			p.mu.Lock()
			at := slices.IndexFunc(p.jobs, func(j *job) bool {
				return j.id == q.Previous && j.retry == "build" && j.state != "running" && j.state != "done" && j.task == q.ID && j.order == task.Do
			})
			if at < 0 {
				p.mu.Unlock()
				return refused(errors.New("This order has changed. Look at Tasks again."))
			}
			if j := p.jobs[at]; j.savedOrder() {
				task.ID = "place:" + j.real
			}
			p.jobs = slices.Delete(p.jobs, at, at+1)
			p.mu.Unlock()
		}
		planned := q.ID
		if strings.HasPrefix(planned, "place:") {
			p.takeOrder(planned)
			planned, task.Title = "", "" // its explanation is not the title of the new job
		}
		p.start(&job{kind: "build", retry: action, order: task.Do, title: name(task), task: planned, with: with},
			func(ctx context.Context) <-chan Event { return n.Build(ctx, task, with) })
	case action == "design" && n.Design != nil:
		if text == "" {
			return refused(errors.New("Write first what is to be designed."))
		}
		if p.underway("design", "") {
			return refused(errors.New("A design is being written already."))
		}
		p.start(&job{kind: "design", retry: action, title: name(Task{Do: text}), order: text, with: with},
			func(ctx context.Context) <-chan Event { return n.Design(ctx, q.Text, nil, with) })
	case action == "reviewplan" && n.ReviewPlan != nil:
		if p.underway("review", thePlan) {
			return refused(errors.New("The plan is being reviewed already."))
		}
		p.start(&job{kind: "review", title: "The plan", task: thePlan, own: thePlan, with: with},
			func(ctx context.Context) <-chan Event { return n.ReviewPlan(ctx, with) })
	case action == "change" && n.ChangePlan != nil:
		if text == "" {
			return refused(errors.New("Write first what should be different."))
		}
		if p.underway("plan", "") {
			return refused(errors.New("A plan is being made already."))
		}
		p.start(&job{kind: "plan", retry: action, order: q.Text, title: name(Task{Do: text}), with: with},
			func(ctx context.Context) <-chan Event { return n.ChangePlan(ctx, text, with) })
	case action == "again" && n.Build != nil:
		run, there := p.run(q.ID)
		if !there {
			return refused(errors.New("This work is not kept any more."))
		}
		p.buildStart.Lock()
		defer p.buildStart.Unlock()
		if p.underway("build", run.ID) || run.Task.ID != "" && p.underway("build", run.Task.ID) {
			return refused(errors.New("A worker is building this already."))
		}
		p.start(&job{kind: "build", title: name(run.Task), task: run.Task.ID, from: run.ID, with: with, mode: of.name(cmp.Or(with.Mode, of.Now))},
			func(ctx context.Context) <-chan Event { return n.Build(ctx, run.Task, with) })
	case action == "fixtree" && n.FixTree != nil:
		return p.anew(request{ID: q.ID, Decision: q.Decision, Text: q.Text, treeRepair: true}, func(ctx context.Context, note string, _ With) <-chan Event {
			return n.FixTree(ctx, q.ID, q.Decision, note)
		})
	case action == "goon" && n.GoOn != nil:
		return p.goOn(q)
	case action == "reopen" && n.Reopen != nil:
		return p.reopen(q)
	case action == "goonafter" && n.GoOnAfter != nil:
		return p.goOnAfter(q)
	case action == "reviewown" && n.ReviewOwn != nil:
		if p.underway("review", q.ID) {
			return refused(errors.New("This is being reviewed already."))
		}
		title := "Your changes"
		p.mu.Lock()
		for _, o := range p.own {
			if o.ID == q.ID {
				title = o.Name
			}
		}
		p.mu.Unlock()
		p.start(&job{kind: "review", title: title, task: q.ID, own: q.ID, with: with},
			func(ctx context.Context) <-chan Event { return n.ReviewOwn(ctx, q.ID, with) })
	case action == "review" && n.Review != nil:
		if run, _ := p.run(q.ID); run.Reviewing || p.underway("review", q.ID) {
			return refused(errors.New("This work is being reviewed already."))
		}
		p.mu.Lock()
		title := ""
		for _, r := range p.runs {
			if r.ID == q.ID {
				title = name(r.Task)
			}
		}
		p.mu.Unlock()
		p.start(&job{kind: "review", title: title, run: q.ID, with: with},
			func(ctx context.Context) <-chan Event { return n.Review(ctx, q.ID, with) })
	default:
		return refused(errors.New("This is not offered here."))
	}
	return done()
}

// task finds a row still offered by the page.
func (p *Page) task(id string) (Task, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range p.tasks {
		if t.ID == id && !p.taken[id] {
			return t, true
		}
	}
	return Task{}, false
}

// A restored order belongs to an earlier start. Its key cannot be reused.
// Hide it even if a reading begun before the press arrives afterwards.
func (p *Page) takeOrder(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.taken == nil {
		p.taken = make(map[string]bool)
	}
	p.taken[id] = true
}

// underway reports whether a job of the kind is on its way, for one run or task or for any.
func (p *Page) underway(kind, of string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.jobs, func(j *job) bool {
		return j.kind == kind && j.state == "running" && (of == "" || j.run == of || j.from == of || j.task == of)
	})
}

// ends reports whether the worker of a run that is over is still ending, or another one goes
// on from it already. Until then a click on Go on would be refused, so its button waits. The
// page's mu is held.
func (p *Page) ends(r Run) bool {
	return r.State != RunRunning && slices.ContainsFunc(p.jobs, func(j *job) bool {
		return j.kind == "build" && j.state == "running" && (j.run == r.ID || j.from == r.ID)
	})
}

func (p *Page) find(id string) *job {
	for _, j := range p.jobs {
		if j.id == id && j.state == "running" {
			return j
		}
	}
	return nil
}

func (p *Page) stop(id string) any {
	p.mu.Lock()
	j := p.find(id)
	var real string
	if j != nil {
		j.stopping, real = true, j.real
	}
	p.mu.Unlock()
	switch {
	case j == nil:
		return refused(errors.New("It has already ended."))
	case real != "" && p.needs.StopJob != nil:
		p.needs.StopJob(real)
	default:
		j.cancel()
	}
	return done()
}

func (p *Page) answer(q request) any {
	mode := p.modes()[q.Engine].name(q.Mode)
	p.mu.Lock()
	j := p.find(q.ID)
	if j == nil || j.question == nil || j.card != q.Question || j.answering || !p.Answers() {
		p.mu.Unlock()
		return refused(errors.New("This question is no longer open."))
	}
	asked, real := j.question, j.real
	at := slices.IndexFunc(asked.Choices, func(c Choice) bool { return c.ID == q.Choice })
	with := q.with()
	change := with != (With{})
	if at < 0 || change && (p.needs.AnswerJobWith == nil || !j.startQuestion() || asked.Choices[at].refuses() || with.Engine == "" || with.Account != "") {
		p.mu.Unlock()
		return refused(errors.New("This choice is not offered."))
	}
	j.answering = true
	no := asked.Choices[at].refuses()
	j.say(asked.ID, no)
	mine := j.refused[asked.ID]
	p.mu.Unlock()
	var err error
	if change || p.needs.AnswerJob == nil {
		err = p.needs.AnswerJobWith(real, asked.ID, q.Choice, with)
	} else {
		err = p.needs.AnswerJob(real, asked.ID, q.Choice)
	}
	p.mu.Lock()
	j.answering = false
	if err != nil {
		if j.other != asked.ID { // the answer of another window stands
			j.unsaid(asked.ID)
		}
		p.mu.Unlock()
		return refused(err)
	}
	if change {
		j.with = with
		j.mode = mode
	}
	// Whatever was told meanwhile, this is the answer that arrived.
	if no {
		j.refused[asked.ID] = mine
	} else {
		j.unsaid(asked.ID)
	}
	if j.other == asked.ID {
		j.other = ""
	}
	delete(j.gone, asked.ID) // if it is told back, that is nothing new
	j.settled = asked.ID
	if j.question == asked {
		j.question = nil
	}
	begins := p.waits(j) != ""
	p.mu.Unlock()
	p.changed()
	if begins {
		p.Again()
	}
	return done()
}

// deliver accepts or declines the work of a run, once at a time.
func (p *Page) deliver(run string, how func(context.Context, string) (Delivery, error)) any {
	p.mu.Lock()
	if p.busy[run] {
		p.mu.Unlock()
		return refused(errors.New("This is being done already."))
	}
	p.busy[run] = true
	var before Run
	if at := slices.IndexFunc(p.runs, func(r Run) bool { return r.ID == run }); at >= 0 {
		before = p.runs[at]
	}
	p.mu.Unlock()
	p.changed()
	delivery, err := how(p.ctx, run)
	p.mu.Lock()
	delete(p.busy, run)
	delete(p.refused, run)
	if err != nil {
		why := &refusal{text: strings.ReplaceAll(err.Error(), "\n", " "), before: before}
		var stands *InTheWay
		if errors.As(err, &stands) {
			why.files, why.own = stands.Files, onlyOwn(err)
		}
		p.refused[run] = why
	}
	version := p.version
	p.mu.Unlock()
	p.Again()
	p.changed()
	if err != nil && onlyOwn(err) && p.needs.Settle != nil {
		// The card names the files, and has the presses that help.
		err = errors.New("Nothing was merged. Choose on its card what becomes of your own changes.")
	}
	if err != nil {
		// A page that has a later version, in which the run is not "unsettled", stops saying why.
		return map[string]any{"status": "refused", "text": err.Error(), "version": version}
	}
	return map[string]any{"status": "done", "delivery": delivery}
}

// onlyOwn reports whether an Accept was refused for the user's uncommitted files and nothing
// else. InTheWay alone does not say so: it can carry any other reason while such files are
// there. The words are those of the refusal itself; anything else is told whole.
func onlyOwn(err error) bool {
	return strings.HasPrefix(err.Error(), "Nothing was merged because there are uncommitted changes in ") && strings.HasSuffix(err.Error(), " before accepting this work.")
}

// refusal is why the work of a run could not be taken in. It is told until that is settled,
// or until the next press.
type refusal struct {
	text            string
	files, conflict []string // what stood in the way then: files of the user, and places with other changes
	decision        string   // the version of the work that was refused
	read            bool     // the run has been read since
	asked           bool     // it only brought up the question about the connection, and that was read
	own             bool     // it says only that the files stand in the way
	before          Run      // the run as it stood when that was pressed
}

func (w *refusal) words() string {
	if w == nil {
		return ""
	}
	return w.text
}

// refusedAs is what the card of a run says about its refusal. It leaves out what the card says
// already beside the presses that settle it. It needs mu.
func (p *Page) refusedAs(r Run) string {
	if w := p.refused[r.ID]; w != nil && w.own && p.needs.Settle != nil && len(w.files) > 0 && slices.Equal(w.files, r.InTheWay) {
		return ""
	}
	if w := p.refused[r.ID]; w != nil && w.asks(r) {
		return "" // asksFirst tells it
	}
	return p.refused[r.ID].words()
}

// asksFirst is what the card of a run says after an Accept that merged nothing and only brought
// up the question whether to connect the branch. The run does not tell what was found in the work
// until that is answered, so the page does, unless the run's own words name it. It needs mu.
func (p *Page) asksFirst(r Run) string {
	w := p.refused[r.ID]
	if w == nil || !w.asks(r) || w.told(r) {
		return ""
	}
	return "Nothing was merged yet. Choose first whether to connect the branch, then accept the work. This was found in it:\n" + strings.Join(w.before.Tree.breaks(), "\n")
}

// asks reports whether r waits for the answer to a question that was not there before this Accept,
// in place of the findings that were.
func (w *refusal) asks(r Run) bool {
	b := w.before
	return b.Tree != nil && b.Tree.Refused && b.JoinID == "" && r.JoinID != "" && r.unconnected() && !r.Joining && r.State == RunFinished && (r.Tree == nil || !r.Tree.Refused)
}

// told reports whether r says by itself what was found in the work before this Accept. It may do so
// in the words that its worker gets, so only the place of a finding is looked for. What is wrong
// with a whole file is told there at its first line.
func (w *refusal) told(r Run) bool {
	return !slices.ContainsFunc(w.before.Tree.breaks(), func(line string) bool {
		place, _, _ := strings.Cut(line, ": ")
		if !strings.Contains(place, ", line ") {
			place += ", line 1"
		}
		return !strings.Contains(r.Why, line) && !strings.Contains(r.Why, place+" ")
	})
}

// whyFirst reports whether what a run says of itself stands before everything else on its card:
// that the project does not build with it, or what was found in it. It needs mu.
func (p *Page) whyFirst(r Run) bool {
	w := p.refused[r.ID]
	return r.unbuilt() || w != nil && w.asks(r) && w.told(r)
}

// settled reports whether what stood in the way is no longer there as it was. r was read
// after the refusal. Another version of the work has not been refused yet. Any other
// refusal stays: nobody tells when that is over.
func (w *refusal) settled(r Run) bool {
	if w.asks(r) {
		w.asked = true
		return false
	}
	if w.asked {
		return true
	}
	if !w.read {
		// Marshal can have connected the branch anew before anybody looked.
		if b := w.before; b.ID != "" && !r.Joining && (b.CanUndoJoin != r.CanUndoJoin || b.JoinID != r.JoinID || b.Connected != r.Connected) {
			return true
		}
		w.read, w.conflict, w.decision = true, r.Conflict, r.Decision
		if len(w.files) == 0 {
			w.files = r.InTheWay
		}
	}
	return w.decision != r.Decision || !slices.Equal(w.files, r.InTheWay) || !slices.Equal(w.conflict, r.Conflict)
}

// settle takes what the user has in no commit out of the way of a run, then accepts it.
func (p *Page) settle(run, conversation, decision string, files []string, aside bool) any {
	kept, ok := p.run(run)
	if !ok || decision != kept.Decision || len(files) == 0 || !slices.Equal(files, kept.InTheWay) {
		return refused(errors.New("The files could not be verified. Check the list again."))
	}
	said := ""
	answer := p.deliver(run, func(ctx context.Context, run string) (Delivery, error) {
		var err error
		if said, err = p.needs.Settle(ctx, run, decision, files, aside); err != nil {
			return Delivery{}, err // the run says what is in the way now
		}
		delivery, err := p.needs.Accept(ctx, run, conversation, decision)
		if err != nil && said != "" {
			err = fmt.Errorf("%s %w", said, err)
		}
		return delivery, err
	})
	if row, _ := answer.(map[string]any); row["status"] == "done" {
		row["text"] = said
	}
	return answer
}

func done() any             { return map[string]any{"status": "done"} }
func refused(err error) any { return map[string]any{"status": "refused", "text": err.Error()} }

func outcome(err error) any {
	if err != nil {
		return refused(err)
	}
	return done()
}
