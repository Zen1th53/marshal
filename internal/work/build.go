package work

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/caches"
	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/leftover"
	"github.com/Zen1th53/marshal/internal/work/messages"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/rework"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// Build gives a task to a new worker: a new engine session in a folder and on a
// branch of its own. Several can run at once, as many as Rules allow. The Job of
// the events is the ID of the run. Nobody has to read the stream; the run goes on.
func (h *Head) Build(ctx context.Context, o BuildOrder) <-chan Event {
	j, err := h.newBuild(ctx, o, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

func (h *Head) newBuild(ctx context.Context, o BuildOrder, chat bool) (*job, error) {
	return h.newWorker(ctx, o, nil, rework.Told{}, false, chat)
}

// TitleOf is the name that the work on a task gets: its title, or the beginning of what
// is to be done. It is empty for a task without a text, which is not built.
func TitleOf(t Task) string {
	if title := strings.TrimSpace(t.Title); title != "" {
		return title
	}
	name := func(line string) string {
		if end := sentenceEnd.FindStringIndex(line); end != nil {
			line = line[:end[0]+strings.LastIndexAny(line[end[0]:end[1]], ".!?")+1]
		}
		return oneLine(line, 72)
	}
	first, rest, more := strings.Cut(strings.TrimSpace(t.Do), "\n")
	for line := first; placeLine.MatchString(line); {
		if !more {
			return name(first) // it has nothing else
		}
		line, rest, more = strings.Cut(strings.TrimSpace(rest), "\n")
		if !placeLine.MatchString(line) && strings.TrimSpace(line) != "" {
			return name(strings.TrimSpace(strings.TrimPrefix(line, "Does:")))
		}
	}
	return name(first)
}

// sentenceEnd is a point behind a word and before a new sentence, so not the one of price.go, 1.22 or "e.g.".
var sentenceEnd = regexp.MustCompile(`[\pL\pN)"”»]{2}[.!?]\s+\p{Lu}`)

// placeLine says where the work goes and not what it is. An order that a lead writes can begin so.
var placeLine = regexp.MustCompile(`^\s*(?:Father|Parent|Folder|Address|Place|Branch|Card):\s*\S*\s*$`)

// newWorker starts a worker. With from it goes on with the work of that run, and
// is told what told says of it.
func (h *Head) newWorker(ctx context.Context, o BuildOrder, from *kept, told rework.Told, solve, chat bool) (*job, error) {
	task := o.Task
	task.Title, task.Do = TitleOf(task), strings.TrimSpace(task.Do)
	task.Title = cmp.Or(messages.Clean(task.Title), task.Title) // it names the branch and commits
	if task.Title == "" {
		return nil, errors.New("This task has no text yet.")
	}
	held, _, err := h.tree()
	if err != nil {
		return nil, err
	}
	if from == nil {
		if o.said.IsZero() {
			o.said = h.saidOf(task)
		}
		if !h.mayTellTask(task, o.said) {
			return nil, errors.New(orderTooOld)
		}
	}
	o.Terms = o.Terms.in(o.Mode)
	// begins finds the place and is what must be so before there is a run.
	begins := func(ctx context.Context) (scope TreeHead, err error) {
		if held {
			if scope, err = h.resolve(ctx, task); err != nil {
				return scope, err
			}
			if from != nil && from.Owner != "" && from.Scope != scope {
				return scope, placeChanged
			}
		}
		if err := h.namelessWork(ctx); err != nil {
			return scope, err
		}
		task.Head, task.Reference = scope.Head, scope.Reference
		o.Task = task
		return scope, nil
	}
	asks := held && !chat // the tool of an engine waits for the answer whether it began
	var scope TreeHead
	if !asks {
		if scope, err = begins(ctx); err != nil {
			return nil, err
		}
	}
	return h.begin(ctx, about{what: "build", title: task.Title, keep: true, chat: chat, stays: o.Talk, account: o.account, terms: o.Terms, unborn: asks, task: task, said: o.said}, func(ctx context.Context, j *job) Event {
		if asks {
			var err error
			if scope, err = begins(h.asksPlace(ctx, j)); err != nil {
				return Event{Kind: Failed, Text: err.Error()}
			}
			j.born()
		}
		j.scope = scope
		return h.build(ctx, j, o, from, told, solve)
	})
}

func (h *Head) build(ctx context.Context, j *job, o BuildOrder, from *kept, told rework.Told, solve bool) Event {
	// What has begun is ended and saved also after a stop.
	whole := context.WithoutCancel(ctx)
	task, choice := o.Task, o.Engine
	fail := func(err error) Event { return Event{Kind: Failed, Text: err.Error()} }
	place, err := h.workers.Look(whole, h.needs.Folder)
	if err != nil {
		return fail(err)
	}
	if choice, err = h.chosenFor(j, Worker, choice); err != nil {
		return fail(err)
	}
	j.does(choice)
	mode := o.Terms.Mode
	if mode.ID == "" && h.needs.StartMode != nil {
		mode = h.needs.StartMode(choice.Engine) // that of now, also when it has to wait
	}
	j.mu.Lock()
	j.terms.Mode = mode
	j.mu.Unlock()
	if task.ID != "" {
		_ = h.claim(task.ID, false) // whoever has claimed it, now a worker has it
	}
	lock, err := h.hold()
	if err != nil {
		return fail(err)
	}
	if o.Origin == "" && o.Terms.conversation != "" {
		o.Origin = "conversation"
	}
	k := kept{Scope: j.scope,
		Run: Run{Origin: o.Origin, Conversation: o.Terms.conversation, ID: j.id, Task: task, Engine: choice.Engine, Model: choice.Model, Effort: choice.Effort, Mode: mode, Account: o.account, State: Running,
			Started: time.Now(), Into: place.Branch, Note: told.Note, Base: place.Base},
		Top: place.Top, Sub: place.Sub, Lock: lock, Choice: choice, Terms: o.Terms, AfterRun: o.AfterRun,
		Language: h.languageOf(task), Said: o.said, Began: j.began.UTC().Round(0),
	}
	if from != nil {
		k.From, k.Top, k.Sub = from.ID, from.Top, from.Sub
		k.AskFindings, k.AskSolve = len(told.Findings) > 0, solve && !told.Merged
		if from.Language != (language.Language{}) {
			k.Language = from.Language
		} else if from.Brought { // its title is that of a commit or a branch
			k.Language = language.Of(told.Note)
		}
		if from.Into != "" {
			k.Into = from.Into
		}
	}
	unlock, err := h.lockWork()
	if err != nil {
		return fail(err)
	}
	err = h.register(k, from)
	unlock()
	if err != nil {
		return fail(err)
	}
	if o.Terms.ask {
		yes, no := h.askFirst(ctx, j, o, from != nil, told.Note)
		if no {
			k.Why = saidNo
			return h.endRun(k, Event{Kind: Finished, Stopped: true, Text: saidNo, Facts: Facts{Engine: choice.Engine, Model: choice.Model}})
		}
		if !yes {
			return h.neverBegan(k, j)
		}
		j.mu.Lock()
		choice, mode, o.account = j.with, j.terms.Mode, j.account
		j.mu.Unlock()
		if o.Engine != choice || o.Terms.Mode != mode {
			o.same = false
		}
		o.Engine, o.Terms.Mode = choice, mode
		k.Engine, k.Model, k.Effort, k.Choice = choice.Engine, choice.Model, choice.Effort, choice
		k.Mode, k.Account, k.Terms = mode, o.account, o.Terms
		if err := h.save(k); err != nil {
			return h.endRun(k, fail(err))
		}
	}
	turn, never := h.waitTurn(ctx, j, o, choice.Engine, &k)
	if never != "" {
		return h.endRun(k, Event{Kind: Failed, Text: never})
	}
	if !turn {
		return h.neverBegan(k, j)
	}
	defer h.leave(j.id)
	h.note(j.id, j.about, "started")
	h.tell(j.about, "started")

	// A memory can have been forgotten during the wait.
	words, left, noted := h.forEngine(k)
	if from == nil && left {
		return h.endRun(k, Event{Kind: Failed, Text: orderTooOld})
	}
	if noted {
		told.Note = ""
	}
	if from != nil {
		before, _, silent := h.forEngine(*from)
		if silent {
			told.Report = ""
			if told.Refusal != "" {
				told.Refusal = h.refusedAnyhow()
			}
		}
		for i, finding := range found(from.Run) {
			if at := slices.Index(told.Findings, finding); at >= 0 {
				told.Findings[at] = found(before.Run)[i]
			}
		}
		if left || silent {
			j.step("forgotten", workerNotTold, ActivityDone)
		}
	}

	// The user's branch can have moved on during the wait.
	mine, err := h.tipOf(whole, k.Top, k.Into)
	if err != nil {
		return h.endRun(k, fail(err))
	}
	start := mine
	k.Base = mine
	if from != nil && !told.Merged {
		_ = h.unsignEnded(whole, *from) // when it fails now, the end of this worker tries it again
		if start, err = deliver.Tip(whole, deliver.Git(h.workers.Git), k.Top, from.Branch); err != nil {
			return h.endRun(k, fail(err))
		}
		if from.Decision != "" && start != from.Commit {
			return h.endRun(k, fail(deliver.SourceChanged))
		}
		k.Base = from.Base
		k.Solve = from.Solve // marks that are left there are still to be solved
		if from.Met != "" {
			k.Met, k.Since, told.Missing = from.Met, from.Since, droppedLines(from.Dropped)
		}
	}
	if from == nil && h.workers.Unsaved(whole, workers.Place{Top: k.Top, Sub: k.Sub, Base: start}) {
		j.step("unsaved", "Starts from your last commit; changes you have not committed are not in it", ActivityDone)
	}
	j.step("folder", "Makes a folder and a branch for the worker", ActivityStarted)
	unlock, err = h.lockWork()
	if err != nil {
		return h.endRun(k, fail(err))
	}
	h.folders.Lock()
	place = workers.Place{Top: k.Top, Sub: k.Sub, Base: start}
	folder, key := workers.Folder{}, ""
	if o.same && from != nil && !told.Merged {
		folder, key = h.reopen(whole, j, &k, from.ID, place, choice.Engine, o.account, words.Task.Title)
	}
	if key == "" {
		k.Path, k.Branch = "", ""
		folder, err = h.createFolder(whole, &k, place)
	}
	h.folders.Unlock()
	unlock()
	if err != nil {
		j.step("folder", "Makes a folder and a branch for the worker", ActivityFailed)
		return h.endRun(k, fail(err))
	}
	j.step("folder", "Makes a folder and a branch for the worker", ActivityDone)
	k.Branch, k.Path, k.Key = folder.Branch, folder.Path, key
	if from != nil {
		_ = h.change(from.ID, func(old *kept) { old.Next = k.ID }) // else the older one only does not name it
	}
	if solve && !told.Merged {
		k.Met = mine
		k.ComparisonFailed = true
		if err := h.save(k); err != nil {
			return h.endRun(k, fail(err))
		}
		if told.Conflict, err = rework.Meet(whole, rework.Git(h.workers.Git), folder.Path, mine); err != nil {
			return h.endRun(k, fail(err))
		}
		told.Met = true
		if k.Since == "" {
			k.Since = deliver.Parted(whole, deliver.Git(h.workers.Git), k.Top, start, mine)
		}
		k.Solve = append(slices.Clone(k.Solve), told.Conflict...)
	}
	beside, _ := h.besides()
	k.TaskFiles = beside[task.ID].Files
	if from != nil && !told.Merged {
		k.TaskFiles = from.TaskFiles
		if k.Scope.Folder != "" {
			k.PriorFiles = from.orderedFiles()
		}
	}
	env := caches.Make(folder.Work, folder.Path)
	k.Caches = len(env) > 0
	if err := h.save(k); err != nil {
		return h.endRun(k, fail(err))
	}

	spoken := h.replyLanguage(words.Language)
	text := brief(words.Task, spoken) + h.besideText(k.TaskFiles)
	if from != nil {
		if told.Own = k.Met != ""; told.Own {
			told.Accepted, told.Mine = h.metWork(whole, k)
		}
		if !told.Merged {
			told.Joined = h.joinedFiles(whole, *from)
		}
		text += rework.Brief(told)
	}
	checked := false
	var sentBack TreeFindings
	settle := func() {
		checked = true
		if k.Caches {
			caches.Drop(folder.Work)
		}
		k.Commit, k.Breaks, k.Unclear = "", nil, ""
		err = h.workers.Settle(whole, folder, task.Title)
		if err != nil {
			err = settleError(whole, folder.Path, err)
		}
		_ = h.unsign(whole, k) // when it fails, Accept tries it again and says so
		h.measure(whole, &k)
		if told.Met && k.Commit != "" && deliver.Has(whole, deliver.Git(h.workers.Git), k.Top, mine, k.Commit) {
			k.Base = mine // what came in from the user is not this worker's change
			h.measure(whole, &k)
		}

		if err == nil {
			_, err = h.checkedTree(whole, &k, k.Base, k.Commit, false)
		}
	}
	if k.Scope.Folder != "" && (from == nil || len(from.Breaks) == 0) {
		j.repair = func(said string) string {
			settle()
			own := k.ownRequests(said)
			if err != nil || len(k.Breaks) == 0 && len(own) == 0 || ctx.Err() != nil {
				return ""
			}
			checked = false
			if k.Caches {
				caches.Make(folder.Work, folder.Path)
			}
			sentBack = k.Breaks
			var orders []string
			if len(k.Breaks) > 0 {
				orders = append(orders, j.repairOrder(k.Breaks), orderedStays, connectionsStay)
			}
			if len(own) > 0 {
				j.step("own", "Sent back to finish: "+own[0], ActivityDone)
				orders = append(orders, "You asked for these edits with Join:, but the files are in your own folder and nobody else makes them. Make them yourself now, unless the user's order says not to:\n"+strings.Join(own, "\n"))
			}
			return strings.Join(orders, "\n")
		}
	}
	if k.Scope.Folder != "" {
		words.TaskFiles = k.TaskFiles
		if !left && h.mayTell(k.Said, k.PriorFiles...) {
			words.PriorFiles = k.PriorFiles
		}
		j.orderedFiles = words.orderedFiles()
	}
	j.branch = k.Branch
	ended := h.mind(j)
	report, last := h.converseFrom(ctx, j, earlier{key, rework.Again(told)}, Worker, folder.Work, choice, spoken, Message{Text: text}, env...)
	ended()
	j.repair = nil
	j.mu.Lock()
	k.Mode, k.Key, k.CutAt = cmp.Or(j.mode, k.Mode), j.key, j.cutAt
	j.mu.Unlock()
	if from != nil && from.State != RunFailed && !told.Merged && k.Scope.Folder != "" {
		k.Join = slices.Clone(from.Join)
	}
	k.keepReport(plain.Text(report, h.named(folder.Path, k.Sub)))
	if len(k.Join) == 0 && len(told.Joined) > 0 && !k.Scope.root() {
		// The user has connected this work once. A worker that does not see those edits cannot take them back.
		k.Join = slices.Clone(from.Join)
	}
	if last.Facts.Engine != "" {
		k.Engine = last.Facts.Engine
	}
	if last.Facts.Model != "" {
		k.Model = last.Facts.Model
	}
	k.TokensIn, k.TokensOut, k.Took = last.Facts.TokensIn, last.Facts.TokensOut, last.Facts.Duration
	if last.Stopped {
		k.Why = j.why()
		last.Text = k.Why
	}
	if !checked {
		settle()
	}
	if err != nil {
		last = Event{Kind: Failed, Text: err.Error(), Facts: last.Facts}
	} else if gone := takenOut(sentBack, k.Breaks); gone != "" && last.Kind == Finished && !last.Stopped {
		k.Why = strings.TrimSpace(k.Why + " " + gone)
	}
	k.Dropped, k.ComparisonFailed = h.missing(whole, k)
	if from != nil && !told.Merged {
		k.Undone = h.undone(whole, &k, *from, told.Met)
		k.Unjoined = told.Joined
	}
	if marked, check := rework.Marked(whole, rework.Git(h.workers.Git), k.Top, k.Commit, k.Solve); check != nil && last.Kind == Finished && !last.Stopped {
		last = Event{Kind: Failed, Text: check.Error(), Facts: last.Facts}
	} else if len(marked) > 0 && last.Kind == Finished && !last.Stopped {
		last = Event{Kind: Failed, Text: marksLeft(marked), Facts: last.Facts}
	}
	if k.Unclear != "" {
		j.step("tree", k.Unclear, ActivityDone)
	}
	last = k.finishRequests(last)
	well := last.Kind == Finished && !last.Stopped
	if well && !k.Empty && k.Commit != "" && k.buildable() { // before it is shown and can be merged
		j.step("build", "Checks that your branch still builds with this work", ActivityStarted)
		k.Builds, k.BuiltOn = h.wouldBuild(ctx, k, k.ID)
		j.step("build", "Checks that your branch still builds with this work", ActivityDone)
	}
	if well && last.Text == "" {
		last.Text = strings.TrimSpace(droppedWords(k.Dropped, k.Into) + " " + k.Undone)
		if k.ComparisonFailed {
			last.Text = incomplete
		}
	}
	if o.Then.Review || o.Then.Merge {
		if well {
			j.then = func() { h.follow(k.ID, k.Commit, o.Then, j.chat) }
		} else {
			k.Follow = "What was to follow was left out, because the worker did not finish."
		}
	}
	return h.endRun(k, last)
}

// orderedStays goes with work that is sent back: what the user ordered is not for a check to undo.
const orderedStays = "Where the user's order, or a later word of the user, asks for exactly what is found above, leave it as it is and say so at the end with its file. The user then decides about it. Put everything else right."

// connectionsStay keeps what the work needs to be of use. The one who connects makes those edits.
const connectionsStay = "The connections that you asked for before still count. Write Join: none needed only when the work is in use without them."

// ownRequests are the edits that a worker asks for in its own folder. A connection is made in the
// folder above, so nobody else makes them. Of the root's folder only the files directly in it are its own.
func (k kept) ownRequests(report string) (own []string) {
	folder := path.Clean(k.Scope.Folder)
	for _, request := range joins(nil, report) {
		file := connect.File(request)
		if path.Dir(file) == folder || !k.Scope.root() && strings.HasPrefix(file, folder+"/") {
			own = append(own, request)
		}
	}
	return own
}

// takenOut tells the user what a worker changed only because its work was sent back. The line of a
// finding can move in the repair. A finding about a reference is settled by taking it out, any
// other one can as well be settled by adding what was missing.
func takenOut(before, after TreeFindings) string {
	var gone, right TreeFindings
	for _, b := range before {
		switch {
		case slices.ContainsFunc(after, func(a TreeBreak) bool { return a.File == b.File && a.Rule == b.Rule }):
		case strings.HasPrefix(b.Rule, "points ") || strings.Contains(b.Rule, " points "):
			gone = append(gone, b)
		default:
			right = append(right, b)
		}
	}
	say := func(all TreeFindings, end string) string {
		if len(all) > 1 {
			end += fmt.Sprintf(" The same goes for %d more.", len(all)-1)
		}
		return all[0].String() + " " + end
	}
	var told []string
	if len(gone) > 0 {
		told = append(told, say(gone, "That is not in the work any more.")+" If you ordered it, send the work back and say so.")
	}
	if len(right) > 0 {
		told = append(told, say(right, "That is put right now."))
	}
	if len(told) == 0 {
		return ""
	}
	return "Marshal sent this work back once: " + strings.Join(told, " ")
}

// stoppedBefore is the Why of a run that the user stopped while it waited for its start.
const stoppedBefore = "It was stopped before it started."

// neverBegan ends a run that was stopped while it waited for its start.
func (h *Head) neverBegan(k kept, j *job) Event {
	k.Why = stoppedBefore
	if j.why() != "" {
		k.Why = "Marshal was closed before this worker started."
	}
	return h.endRun(k, Event{Kind: Finished, Stopped: true, Facts: Facts{Engine: k.Choice.Engine, Model: k.Choice.Model}})
}

func marksLeft(files []string) string {
	return "The conflicts are not solved: there are still conflict marks in " + strings.Join(files, ", ") + "."
}

// register publishes the replacement while decisions on its predecessor are excluded.
func (h *Head) register(k kept, from *kept) error {
	if from != nil {
		all, err := h.everyRun()
		if err != nil {
			return err
		}
		at := slices.IndexFunc(all, func(r kept) bool { return r.ID == from.ID })
		if from.Decision != "" && (at < 0 || all[at].decision() != from.Decision || all[at].Newer != "") {
			return staleDecision
		}
		if at < 0 || all[at].State != from.State {
			return errors.New("This work changed. Check the latest version before sending it back.")
		}
	}
	return h.save(k)
}

// tipOf is the last commit of the user's branch, or of what is open when that is
// on no branch.
func (h *Head) tipOf(ctx context.Context, top, branch string) (string, error) {
	if branch != "" {
		return deliver.Tip(ctx, deliver.Git(h.workers.Git), top, branch)
	}
	place, err := h.workers.Look(ctx, h.needs.Folder)
	return place.Base, err
}

// measure notes what the worker's branch has now.
func (h *Head) measure(ctx context.Context, k *kept) {
	tip, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch)
	if err != nil {
		return
	}
	k.Commit = tip
	files, added, removed, err := deliver.Count(ctx, deliver.Git(h.workers.Git), k.Top, k.Base, tip)
	if err == nil {
		k.Files, k.Added, k.Removed, k.Empty = files, added, removed, files == 0
	}
}

// Read complete requests before cutting the report for display.
func (k *kept) keepReport(report string) {
	k.Report = shortened(report)
	if k.Scope.Folder == "" {
		return
	}
	first, second, again := strings.Cut(report, afterRepair)
	k.Join = asksAnew(k.Join, first)
	if !again {
		return
	}
	asked := k.Join
	k.Join = asksAnew(asked, second)
	// Sent back for something else, a worker can take its requests back while nothing uses its work.
	if len(k.Join) == 0 && !k.Scope.root() && !connect.InUse(k.folder().In(k.Sub), k.Scope.Folder) {
		k.Join = asked
	}
}

func (k *kept) finishRequests(last Event) Event {
	if k.Empty || last.Stopped {
		k.Join = nil
		return last
	}
	if last.Kind != Finished || len(k.Join) == 0 {
		return last
	}
	if own := k.ownRequests(afterReport(k.Report)); len(own) > 0 {
		k.Why = strings.TrimSpace(k.Why + " The worker did not make an edit that its work needs, and nobody else makes it: " + strings.Join(own, "; ") + ". Send the work back for it, or the work may do nothing.")
	}
	k.Join = slices.DeleteFunc(k.Join, func(request string) bool { return !connect.ParentEdit(k.Scope.Folder, request) })
	if len(k.Join) == 0 {
		return last
	}
	project, edit, err := k.folder().In(k.Sub), "", error(nil)
	k.Join = slices.DeleteFunc(k.Join, func(request string) bool { return connect.Missing(project, request) })
	if len(k.Join) == 0 {
		card := connect.CardEdit(project, k.Scope.Folder)
		if card == "" {
			k.Why = strings.TrimSpace(k.Why + " Marshal does not offer to connect this work, because the worker named a file that is not there.")
			return last
		}
		k.Join = []string{card} // who connects can still find the file that is to use the branch
	}
	edit, err = connect.MissingEdit(project, k.Scope.Folder, k.Join)
	if err != nil {
		// Connecting cannot help where no file can use the branch.
		k.Join = nil
		k.Why = strings.TrimSpace(k.Why + " Nothing uses this work yet, and Marshal found no code file directly above " + k.Scope.Folder + " that could be connected to it.")
		return last
	}
	if edit != "" {
		k.Join = append(k.Join, edit)
	}
	return last
}

// mostReport is how much of a worker's report is kept, in bytes.
const mostReport = 64 << 10

func shortened(report string) string {
	if len(report) <= mostReport {
		return report
	}
	return strings.ToValidUTF8(report[:mostReport], "") + "\n…\n(The rest of this report was left out, because it is very long.)"
}

// endRun saves how a run ended and returns the last event of its stream.
func (h *Head) endRun(k kept, last Event) Event {
	k.Ended = time.Now()
	if k.Branch == "" && k.Owner == "" {
		k.Started = k.Ended
	}
	switch {
	case last.Kind == Failed:
		k.AccountGone = last.AccountGone
		k.State, k.Why, k.Button, k.Limit = RunFailed, last.Text, last.Button, last.Limit
	case last.Stopped:
		k.State = RunStopped
		if j := h.job(k.ID); j != nil {
			k.Closed = j.cutOff()
		}
	default:
		k.State, k.Through = RunFinished, true
	}
	if j := h.job(k.ID); j != nil {
		h.keepSteps(j)
	}
	err := h.saveEnd(k)
	if err != nil {
		if j := h.job(k.ID); j != nil {
			j.mu.Lock()
			j.final = &k
			j.then = nil
			j.mu.Unlock()
		}
		return Event{Kind: Failed, Text: err.Error()}
	}
	return last
}

// saveEnd never overwrites a damaged record with a result built from an older copy.
func (h *Head) saveEnd(k kept) error {
	unlock, err := h.lockRecords()
	if err != nil {
		return err
	}
	defer unlock()
	h.records.Lock()
	defer h.records.Unlock()
	r, found, err := h.needs.Store.Load(runKind, k.ID)
	var now kept
	if err != nil || found && !decodeRun(r, k.ID, &now) {
		return errors.New("The saved run could not be read. The worker's result could not be recorded.")
	}
	if found {
		if now.State != Running {
			return errors.New("The run already ended. Its saved result was left unchanged.")
		}
		k.Next = now.Next
	}
	return h.save(k)
}

// named is how files are named in what an engine wrote: relative to the project,
// whether they are in the folder it worked in or in the user's own.
func (h *Head) named(top, sub string) []plain.Folder {
	return append(plain.Folders(top, sub, h.needs.Folder), plain.Folders(h.needs.Folder, "", h.needs.Folder)...)
}

// brief is what a worker is told.
func brief(t Task, spoken language.Language) string {
	text := `You do one task in a project. The folder you are in is a copy of the project made only for you, on its own Git branch. Work only in this folder and stay on this branch. You may commit; what you leave uncommitted is committed for you when you end. A commit message says only what was changed: no line about who or which tool made it, so no Co-Authored-By, no "Generated with" and no link to a session. Do not push and do not merge.
` + spoken.Ask() + `
End with a few plain sentences for the user: what you did, and what you did not do or could not check. Name files relative to the project's folder, and use no Markdown.

The task: ` + t.Title
	if t.Do != "" {
		text += "\nWhat is to be done: " + t.Do
	}
	if t.Done != "" {
		text += "\nIt is done when: " + t.Done
	}
	return text
}

// createFolder records both names before worktree creation can leave either behind.
func (h *Head) createFolder(ctx context.Context, k *kept, place workers.Place) (workers.Folder, error) {
	words, _, _ := h.forEngine(*k) // an engine reads the name of the branch
	plan := h.workers.Plan(ctx, place, k.ID, words.Task.Title)
	k.Path, k.Branch = plan.Path, plan.Branch
	if err := h.save(*k); err != nil {
		k.Path, k.Branch = "", ""
		return workers.Folder{}, err
	}
	folder, err := h.workers.Start(ctx, place, plan)
	if err != nil && !leftover.There(k.Path) {
		k.Path = ""
		if _, gone := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch); gone != nil {
			k.Branch = ""
		}
	}
	return folder, err
}
