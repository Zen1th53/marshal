package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// manualBuildMark is a Manual build in flight: the owner's /marshal build
// runs the worker inside one command, so without it the Board showed no
// worker, an idle lane, a task "waiting" and a footer still waiting for a
// command while the worker ran.
type manualBuildMark struct {
	runID, task, provider string
	started               time.Time
}

// manualBuildPoll is how often a running Manual build republishes the run.
var manualBuildPoll = time.Second

// manualBuildStage reports whether a Manual stage runs a worker.
func manualBuildStage(stage string) bool {
	return stage == "build" || stage == "build.skip-tests" || stage == "build.from-scratch"
}

// trackManualBuild shows a Manual build as running until the returned stop
// is called: the panel says what is being built and the run snapshot is
// republished while the worker works, so the task, its lane and the worker
// count follow the store.
func (w *Workspace) trackManualBuild(m *marshalSession, service *app.MarshalService, runID, provider, stage, task string) (stop func()) {
	if !manualBuildStage(stage) || task == "" {
		return func() {}
	}
	mark := &manualBuildMark{runID: runID, task: task, started: time.Now()}
	note := "building " + task
	if service != nil {
		// The worker is read once, before the mark is shared with the paint.
		if run, err := service.Snapshot(context.Background(), runID); err == nil {
			if i := manualTaskIndex(run, task); i >= 0 && run.Tasks[i].Worker != "" {
				mark.provider = providerName(run.Tasks[i].Worker)
				note += " with " + mark.provider
			}
		}
	}
	// The footer leads with this note while the build runs, so it names the
	// key that stops it; the note published when the build ends does not.
	note += " · " + manualStopKeyHint
	publish := func() {
		if service == nil || m == nil {
			w.requestRepaint()
			return
		}
		run, err := service.Snapshot(context.Background(), runID)
		if err != nil {
			return
		}
		// The worker can change at dispatch (a provider out of limit hands
		// the task to another): the note names the one the run records now.
		note := note
		if i := manualTaskIndex(run, task); i >= 0 && run.Tasks[i].Worker != "" {
			note = "building " + task + " with " + providerName(run.Tasks[i].Worker) + " · " + manualStopKeyHint
		}
		if clock := w.manualBuildClock(runID, task); clock != "" {
			note += " · " + clock
		}
		var tasks []string
		for _, other := range w.runningManualBuilds() {
			if other.runID == runID {
				tasks = append(tasks, other.task)
			}
		}
		if len(tasks) > 1 {
			// Several builds of the run share the note: each has its lane
			// and its time there.
			note = "building " + strings.Join(tasks, ", ") + " · /stop"
		}
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, note))
	}
	w.manualBuild.Store(mark)
	w.manualBuildsMu.Lock()
	if w.manualBuilds == nil {
		w.manualBuilds = map[*manualBuildMark]struct{}{}
	}
	w.manualBuilds[mark] = struct{}{}
	w.manualBuildsMu.Unlock()
	publish()
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(manualBuildPoll)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				publish()
			}
		}
	}()
	// stop waits for the poller, so no "building" panel lands after the
	// caller publishes the build's outcome.
	return func() {
		close(done)
		<-finished
		w.manualBuildsMu.Lock()
		delete(w.manualBuilds, mark)
		w.manualBuildsMu.Unlock()
		w.manualBuild.CompareAndSwap(mark, nil)
		w.requestRepaint()
	}
}

// manualBuildClock is "12m of 1h00m": the running build attempt's time so
// far and its limit, or "" when no attempt of task runs.
func (w *Workspace) manualBuildClock(runID, task string) string {
	for _, a := range w.manualAttempts(context.Background(), runID) {
		if a.Stage == "build" && a.TaskID == task && a.Finished.IsZero() && !a.Deadline.IsZero() {
			return manualBuildClockText(time.Since(a.Started), a.Deadline.Sub(a.Started))
		}
	}
	return ""
}

func manualBuildClockText(elapsed, limit time.Duration) string {
	if limit <= 0 {
		return ""
	}
	return firstSet(compactDur(elapsed.Truncate(time.Minute)), "0m") + " of " + compactDur(limit.Round(time.Minute))
}

func manualTaskIndex(run marshal.Run, task string) int {
	for i := range run.Tasks {
		if run.Tasks[i].PlanTaskID == task {
			return i
		}
	}
	return -1
}

// runningManualBuilds is every Manual build this process runs now, the
// oldest first.
func (w *Workspace) runningManualBuilds() []*manualBuildMark {
	var marks []*manualBuildMark
	w.manualBuildsMu.Lock()
	for mark := range w.manualBuilds {
		marks = append(marks, mark)
	}
	w.manualBuildsMu.Unlock()
	if last := w.manualBuild.Load(); last != nil && !slices.Contains(marks, last) {
		marks = append(marks, last)
	}
	slices.SortFunc(marks, func(a, b *manualBuildMark) int { return a.started.Compare(b.started) })
	return marks
}

// manualBuildWorkers are the workers of the Manual builds running for
// runID, one lane each, for the tasks no window or heartbeat lists yet.
func (w *Workspace) manualBuildWorkers(runID string, listed map[string]bool) []boardmodel.Worker {
	var out []boardmodel.Worker
	lanes := map[string]int{}
	for _, mark := range w.runningManualBuilds() {
		if mark.runID != runID || listed[mark.task] {
			continue
		}
		provider := firstSet(mark.provider, "worker")
		lanes[provider]++
		// The build itself is the worker's liveness: it beats while it runs.
		out = append(out, boardmodel.Worker{ID: fmt.Sprintf("%s-%d", provider, lanes[provider]), Provider: provider, TaskID: mark.task, Heartbeat: true, Started: mark.started, Beat: time.Now()})
	}
	return out
}

// manualBuildWorker is the first of manualBuildWorkers.
func (w *Workspace) manualBuildWorker(runID string, listed map[string]bool) (boardmodel.Worker, bool) {
	if all := w.manualBuildWorkers(runID, listed); len(all) > 0 {
		return all[0], true
	}
	return boardmodel.Worker{}, false
}

// manualTasksBuilding names the tasks of runID that a Manual build works on now.
// free is false while such a build leaves no other step of the run to offer: in
// the governed edition, where a build holds the session, and in a window that
// only hears that some task is being built.
func (w *Workspace) manualTasksBuilding(runID string) (tasks map[string]bool, free bool) {
	if w.attachedWindow() || !marshal.ManualSafeguardsOptional {
		return nil, !w.manualBuildRunning(runID)
	}
	tasks = map[string]bool{}
	for _, mark := range w.runningManualBuilds() {
		if mark.runID == runID {
			tasks[mark.task] = true
		}
	}
	return tasks, true
}

// manualBuildRunning reports whether a Manual build of runID runs now.
func (w *Workspace) manualBuildRunning(runID string) bool {
	if w.attachedWindow() {
		v := w.attached.now()
		return v.Building && v.RunID == runID
	}
	for _, mark := range w.runningManualBuilds() {
		if mark.runID == runID {
			return true
		}
	}
	return false
}

// manualMergeRunning reports whether a merge of runID runs in this process.
func (w *Workspace) manualMergeRunning(runID string) bool {
	if w.attachedWindow() {
		v := w.attached.now()
		return v.Merging && v.RunID == runID
	}
	w.manualBuildsMu.Lock()
	defer w.manualBuildsMu.Unlock()
	return w.manualMerging[runID] > 0
}

// manualStageMark is a Manual planning stage in flight in this process.
type manualStageMark struct {
	stage  string
	since  time.Time
	cancel context.CancelFunc
	done   chan struct{}
	resume func(context.Context) (string, error)
}

// manualStageWork is what a Manual planning stage does, as the NOW line
// says it while the stage runs.
func manualStageWork(stage string) string {
	stage = strings.TrimPrefix(stage, manualChatStagePrefix)
	switch stage {
	case "goal":
		return "saving your goal"
	case "plan":
		return "drafting the requirements and design"
	case "architecture":
		return "drafting the architecture"
	case "tasks":
		return "planning the tasks"
	}
	return "working on your request"
}

// beginManualStage marks a Manual planning stage as running. A second
// command while one runs is refused with a plain answer rather than racing
// the first (two "tasks" presses used to leave a hidden plan-version
// conflict); the answer says how to cancel the running one. The returned
// context ends when the owner stops the stage (stopManualStage). release
// ends the mark.
func (w *Workspace) beginManualStage(ctx context.Context, stage string, resume func(context.Context) (string, error)) (context.Context, func(), string) {
	ctx, cancel := context.WithCancel(ctx)
	mark := &manualStageMark{stage: stage, since: time.Now(), cancel: cancel, done: make(chan struct{}), resume: resume}
	if !w.manualStage.CompareAndSwap(nil, mark) {
		cancel()
		busy := "a Manual step"
		if cur := w.manualStage.Load(); cur != nil {
			// The stage really runs in this process: say for how long, so
			// "wait" is never given for something that is not running.
			busy = manualStageWork(cur.stage) + " (running for " + structureDraftClock(time.Since(cur.since)) + ")"
		}
		next := "Use Stop on the Board or wait for it to finish."
		switch sourceOfContext(ctx) {
		case commandSourceWeb:
			next = "Use Stop on the Web Board or wait for it to finish."
		case commandSourceChat:
			next = "Say \"stop planning\" here to cancel it, or wait for it to finish."
		}
		return ctx, func() {}, "The Marshal is still " + busy + ". " + next
	}
	w.requestRepaint()
	return ctx, func() {
		cancel()
		w.manualStage.CompareAndSwap(mark, nil)
		close(mark.done)
		w.requestRepaint()
	}, ""
}

// stopManualStage cancels the Manual planning stage this process runs, if
// any, and says so plainly; ok is false when none runs.
func (w *Workspace) stopManualStage() (reply string, ok bool) {
	mark := w.manualStage.Load()
	if mark == nil || mark.cancel == nil {
		return "", false
	}
	mark.cancel()
	w.manualStage.CompareAndSwap(mark, nil)
	w.requestRepaint()
	return "Stopped " + manualStageWork(mark.stage) + "; nothing from it is saved. Give your next order.", true
}

// manualNextStep is the NOW line of a Manual goal with nothing running:
// the owner's command is the next step, so no Marshal activity is implied
// and no timer counts.
const manualNextStep = "the next step is yours: /marshal plan, /marshal architecture or /marshal tasks"

// manualSavedStep is that line once the requirements and the design are saved.
const manualSavedStep = "Requirements and design saved. Draft the architecture or generate tasks."

// applyManualFlow makes a Manual project's planning read as it is: while a
// stage this process runs is in flight it says so and counts its time;
// otherwise the owner's turn, never "the Marshal is reading your goal".
func (w *Workspace) applyManualFlow(in *flowIn) {
	in.manual = w.manualModeSeen.Load()
	if in.hasRun && in.panel != nil {
		// A Manual run moves only on the owner's command: with nothing
		// running, the next command is the owner's turn, never "running".
		in.manualTurn = w.manualTurnNow(in.panel.RunID, in.run, in.v)
		if stop := w.manualRefused.Load(); stop != nil && stop.started && stop.runID == in.panel.RunID {
			in.manualStop = stop
		}
	}
	if !in.manual || in.hasRun {
		return
	}
	step := 1
	if in.milestone != nil {
		step = in.milestone.Step
	}
	if mark := w.manualStage.Load(); mark != nil {
		in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: step, Now: "the Marshal is " + manualStageWork(mark.stage) + "…"}, Since: mark.since}
		return
	}
	if in.planning || !in.goalGiven || in.milestone != nil && in.milestone.OwnerTurn {
		return
	}
	next := manualNextStep
	if w.store != nil {
		binding := store.ManualGoalBinding{ID: in.goal.ID, Revision: in.goal.Revision, Session: in.goal.SessionID}
		if notes, err := w.store.ManualPlanNotes(w.workers.context(), w.projectID, binding); err == nil && notes.Requirements != "" {
			next = manualSavedStep
		}
	}
	in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: step, Now: next, OwnerTurn: true}}
}

// manualStageSentences are the Manual stage refusals the runtime already
// writes for people. They are long or name a /marshal command, so the
// generic rule would have hidden them behind the log file.
var manualStageSentences = []string{"the worker stopped without changes", "the hand-in of ", "merge all tasks", "task has no hand-in", "task checks are required", "task review is required", "task ", "merge every task", "there is no task "}

// manualPlainError shows a Manual stage's own refusal on screen. Build
// outcomes already bound their details and keep the check exits visible.
func manualPlainError(err error) error {
	if err == nil {
		return nil
	}
	var plain *plainSentenceError
	if errors.As(err, &plain) {
		return err
	}
	var unchecked *app.ProviderNotCheckedError
	var chosen *app.OwnerWorkerError
	switch {
	case errors.As(err, &chosen):
		// The owner's provider cannot run: the reason and the choices, whole.
		return plainSentence(ownerWorkerText(chosen), err)
	case errors.As(err, &unchecked):
		// Already a sentence naming the provider and what to do next.
		return plainSentence(unchecked.Error(), err)
	case app.DeliveryStopSentence(err) != "":
		return plainSentence(app.DeliveryStopSentence(err), err)
	case errors.Is(err, model.ErrNotFound) && strings.Contains(err.Error(), "marshal_runs"):
		return plainSentence("There is no open run yet. Give an order first: MARSHAL adds it to a new run as a task.", err)
	case errors.Is(err, projectcontext.ErrReviewPending):
		// Accepting without review exists only where Manual's safeguards
		// are optional; the governed edition refuses it.
		text := "This run's review needs the project's accepted architecture, which is not accepted yet. Accept it on the Web Board (w)"
		if marshal.ManualSafeguardsOptional {
			text += ", or accept the task without review"
		}
		return plainSentence(text+".", err)
	}
	safe := redaction.Diagnostic(err.Error())
	text, _, _ := strings.Cut(safe, "\n")
	lower := strings.ToLower(text)
	for _, prefix := range manualStageSentences {
		if strings.HasPrefix(lower, prefix) {
			if r := []rune(text); len(r) > 300 && prefix != "the worker stopped without changes" && prefix != "the hand-in of " {
				text = string(r[:300]) + "…"
			}
			return plainSentence(strings.ToUpper(text[:1])+text[1:], err)
		}
	}
	if safe != err.Error() {
		return plainSentence(safe, err)
	}
	return err
}

// ownerStop is the cancel a Manual run stage takes from its command: the
// owner's Ctrl+C stops the stage, but the command lane's own deadline does
// not. A worker build routinely outlasts that deadline, and cutting it off
// left the task sent back for rework with the run paused.
func ownerStop(ctx context.Context, cancel context.CancelFunc) func() {
	return func() {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cancel()
		}
	}
}
