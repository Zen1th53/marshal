package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// manualIdleFlow is the Board input of a Manual run whose order task is
// queued with no worker running, as a chat order leaves it when its build
// does not start.
func manualIdleFlow(w *Workspace, state marshal.TaskState) (flowIn, marshal.Run) {
	now := time.Date(2026, 12, 5, 21, 39, 0, 0, time.UTC)
	run := marshal.Run{State: marshal.Approved, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual, ReworkLimit: 2},
		Tasks: []marshal.Task{{PlanTaskID: "order-1", Title: "Add mul with a test", Worker: "codex", State: state, Files: []string{"calc.py"}}}}
	if state == marshal.HandedIn {
		run.State = marshal.Reviewing
		// A hand-in whose check passed: since v0.8.11 ("Marshal says whether
		// your check ran") a hand-in with no check leads with "check not run".
		t := &run.Tasks[0]
		t.Checks = []marshal.Check{{Command: "python3 -m unittest"}}
		t.ResultCommit, t.OwnerCheckCommit, t.OwnerCheckCommand, t.OwnerCheckState = "c0ffee", "c0ffee", "python3 -m unittest", marshal.OwnerCheckPassed
	}
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: now}, nil)
	p := &MarshalPanel{RunID: "R-1", Provider: "codex", State: run.State, Board: b, run: run}
	in := flowIn{now: now, hasRun: true, panel: p, run: run, v: boardVisual{board: b, now: now}}
	w.applyManualFlow(&in)
	return in, run
}

func manualHomeText(in flowIn, home homeIn) (string, homePrimary) {
	b := vm.Board{Now: in.now, Top: flowTop(in), NowLine: flowNowLine(in), Tasks: flowTasks(in)}
	p := homePrimaryOf(b, home)
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
	return strings.Join(renderHome(v, b, p, 160, 24), "\n"), p
}

// Trials: a Manual chat order left order-1 queued with no worker; the
// Board said "RUNNING · 0 workers", "From you: nothing · next ask: final
// review before merge" and "order-1 waiting (unknown)", and y said "Nothing
// waits for you". The Board now says the next command is the owner's, names
// a refused build's reason, and y runs the step or the check that fixes it.
func TestManualIdleRunNamesTheOwnersNextStep(t *testing.T) {
	w := &Workspace{}
	in, _ := manualIdleFlow(w, marshal.Queued)
	if in.manualTurn == nil {
		t.Fatal("an idle Manual run has no owner step")
	}
	if state, _ := flowState(in); state != "YOUR TURN" {
		t.Fatalf("top state %q with no worker running", state)
	}
	from, ok := fromYou(in)
	if ok || from != "order-1 is ready to build" {
		t.Fatalf("from you = %q (ok=%v)", from, ok)
	}
	if next := nextAsk(in); next != "" {
		t.Fatalf("next ask %q in a Manual run", next)
	}
	tasks := flowTasks(in)
	if len(tasks) != 1 || tasks[0].Waiting == nil || tasks[0].Waiting.Code != vm.WaitOwner || !strings.Contains(tasks[0].Waiting.Label, "build order-1") {
		t.Fatalf("task row waits = %+v", tasks[0].Waiting)
	}
	text, p := manualHomeText(in, homeIn{manual: in.manualTurn})
	if p.kind != "manual" || p.label != "build order-1" {
		t.Fatalf("y = %+v", p)
	}
	for _, bad := range []string{"nothing", "final review", "o decides here", "unknown", "RUNNING"} {
		if strings.Contains(text, bad) {
			t.Fatalf("home says %q:\n%s", bad, text)
		}
	}
	if !strings.Contains(text, "order-1 is ready to build — y build order-1") {
		t.Fatalf("home lacks the owner's step:\n%s", text)
	}

	// The build was refused for want of a provider check: the Board names
	// the reason in the refusal's own first sentence. Since v0.9.3
	// ("Providers check themselves when used") Home offers no check step:
	// MARSHAL checks a provider when a build first uses it.
	w.noteManualRefusal("R-1", "order-1", false, &app.ProviderNotCheckedError{Provider: "codex"})
	in, _ = manualIdleFlow(w, marshal.Queued)
	from, _ = fromYou(in)
	if from != "order-1 build did not start: codex has not been checked yet, so the work did not start" {
		t.Fatalf("from you after the refusal = %q", from)
	}
	if text, p := manualHomeText(in, homeIn{manual: in.manualTurn}); p.kind == "verify" || strings.Contains(text, "y check codex") {
		t.Fatalf("Home offers a provider check after the refusal = %+v:\n%s", p, text)
	}
	if tasks := flowTasks(in); !strings.Contains(tasks[0].Waiting.Label, "codex has not been checked yet") {
		t.Fatalf("task row after the refusal = %+v", tasks[0].Waiting)
	}
	// Once the build starts, the refusal no longer shows.
	w.clearManualRefusal("R-1", "order-1")
	in, _ = manualIdleFlow(w, marshal.Queued)
	if from, _ := fromYou(in); from != "order-1 is ready to build" {
		t.Fatalf("from you after the build started = %q", from)
	}

	// An architecture review waiting in the browser does not hide the
	// order's next step. Since v0.9.14 ("From you shows the most urgent
	// thing first ... and only then the architecture") From you names the
	// step alone, no "+1 more"; both stay among the owner's asks, and the
	// task row names the step.
	in.v.gates = []ownerGate{{key: "arch-1", kind: "architecture", title: "waits for you in the browser"}}
	in.manualTurn = &manualTurn{runID: "R-1", task: "order-1", step: "build"}
	if from, ok := fromYou(in); ok || from != "order-1 is ready to build" {
		t.Fatalf("from you with an architecture card = %q (ok=%v)", from, ok)
	}
	asks := ownerAsks(in)
	if !slices.ContainsFunc(asks, func(a ownerAsk) bool { return a.kind == "architecture" }) ||
		!slices.ContainsFunc(asks, func(a ownerAsk) bool { return a.line == "order-1 is ready to build" }) {
		t.Fatalf("owner asks with an architecture card = %+v", asks)
	}
	if tasks := flowTasks(in); tasks[0].Waiting == nil || tasks[0].Waiting.Code != vm.WaitOwner || !strings.Contains(tasks[0].Waiting.Label, "build order-1") {
		t.Fatalf("task row with an architecture card = %+v", tasks[0].Waiting)
	}

	// A handed-in order waits for the owner, not "a reviewer": in the
	// default edition for its merge (review optional), in the governed
	// edition for its review.
	in, _ = manualIdleFlow(w, marshal.HandedIn)
	want := "order-1 is built · your check passed: review it"
	if marshal.ManualSafeguardsOptional {
		want = "order-1 is built · your check passed: merge it"
	}
	if from, _ := fromYou(in); !strings.HasPrefix(from, want) {
		t.Fatalf("from you with a hand-in = %q", from)
	}
	if tasks := flowTasks(in); tasks[0].Waiting == nil || tasks[0].Waiting.Code != vm.WaitOwner {
		t.Fatalf("hand-in row = %+v", tasks[0].Waiting)
	}
}

// While a Manual build runs in this process the run is not the owner's turn.
func TestManualRunningBuildIsNotTheOwnersTurn(t *testing.T) {
	w := &Workspace{}
	w.manualBuild.Store(&manualBuildMark{runID: "R-1", task: "order-1", started: time.Now()})
	in, _ := manualIdleFlow(w, marshal.Queued)
	if in.manualTurn != nil {
		t.Fatalf("a running build is shown as the owner's turn: %+v", in.manualTurn)
	}
}

// An Auto run keeps its own wording.
func TestAutoRunHasNoManualTurn(t *testing.T) {
	w := &Workspace{}
	in, run := manualIdleFlow(w, marshal.Queued)
	run.Settings.WorkMode = marshal.WorkModeAuto
	in.run, in.panel.run, in.manualTurn = run, run, nil
	w.applyManualFlow(&in)
	if in.manualTurn != nil || manualTaskWaiting(in, boardmodel.TaskRow{ID: "order-1", State: boardmodel.TaskQueued}, nil, nil) != nil {
		t.Fatal("an Auto run got a Manual turn")
	}
}

// Trials: a Manual review answered "REQUIRED_CONTEXT_REVIEW_PENDING" and an
// empty "Review result for order-1: ." The refusals now read as sentences.
func TestManualStageErrorsAreSentences(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("Marshal model turn: %w", projectcontext.ErrReviewPending),
		&app.ProviderNotCheckedError{Provider: "claude"},
		&app.ProviderNotCheckedError{Provider: "codex", CheckFailed: errors.New("unavailable: codex is not signed in")},
	} {
		got := manualPlainError(err).Error()
		if strings.Contains(got, "REQUIRED_CONTEXT") || strings.Contains(got, "unavailable:") || !strings.HasSuffix(got, ".") {
			t.Fatalf("%v reads %q", err, got)
		}
		if uncheckedProvider(err) == "" && !strings.Contains(got, "architecture") {
			t.Fatalf("%v reads %q", err, got)
		}
	}
	if got := manualPlainError(fmt.Errorf("%w: marshal_runs", model.ErrNotFound)).Error(); !strings.HasPrefix(got, "There is no open run yet") {
		t.Fatalf("no run reads %q", got)
	}
}

// After the first merge a Manual run is in Merging while other accepted
// tasks wait: From you said "nothing" there, and the owner had no cue to
// merge the rest. Merging is the owner's turn like any other idle state.
func TestManualMergingRunOffersTheNextMerge(t *testing.T) {
	w := &Workspace{}
	_, run := manualIdleFlow(w, marshal.Accepted)
	run.State = marshal.Merging
	run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: "order-0", Title: "merged", Worker: "codex", State: marshal.Merged, Files: []string{"a.py"}})
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: time.Now()}, nil)
	turn := w.manualTurnNow("R-1", run, boardVisual{board: b})
	if turn == nil || turn.step != "merge" || turn.task != "order-1" {
		t.Fatalf("Merging run turn = %+v, want merge order-1", turn)
	}
}

// Trial: a Manual build stopped because Git had no identity and paused the
// run. After the owner set the identity, y only resumed the run and a second
// y was needed for the build (manualTurnNow saw no turn while paused). Now
// y builds the task in one press; that build clears the pause.
func TestManualIdentityPauseYBuildsInOnePress(t *testing.T) {
	w := &Workspace{}
	_, run := manualIdleFlow(w, marshal.Queued)
	run.State = marshal.AwaitingUser
	run.Pause = &marshal.Pause{Reason: "Git has no user.email here", Code: marshal.CodeGitIdentity, Action: marshal.PauseResume, ResumeState: marshal.Approved, TaskID: "order-1"}
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: time.Now()}, nil)
	turn := w.manualTurnNow("R-1", run, boardVisual{board: b})
	if turn == nil || turn.step != "build" || turn.task != "order-1" || !turn.afterPause {
		t.Fatalf("identity-paused run turn = %+v, want build order-1", turn)
	}
	paused := vm.Board{Paused: &vm.Paused{Actions: []vm.Key{{Key: "⏎", Label: "resume"}}}}
	if p := homePrimaryOf(paused, homeIn{manual: turn}); p.kind != "manual" || p.label != "build order-1" {
		t.Fatalf("y on the identity pause = %+v, want build order-1", p)
	}
	// Any other pause keeps its card's own action.
	run.Pause.Code = marshal.CodeBudget
	if turn := w.manualTurnNow("R-1", run, boardVisual{board: b}); turn != nil {
		t.Fatalf("a budget pause offered %+v", turn)
	}
}

func TestReleaseBoardDropsSatisfiedDependencyRefusal(t *testing.T) {
	w := &Workspace{}
	_, run := manualIdleFlow(w, marshal.Queued)
	run.Tasks[0].DependsOn = []string{"slugify"}
	run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: "slugify", State: marshal.Merged})
	w.noteManualRefusal("R-1", "order-1", false, &app.DispatchAdmissionError{Admission: app.DispatchAdmission{
		Code: app.AdmissionDependencyUnmerged, Reason: "dependency is not merged: waits on slugify",
	}})
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run}, nil)
	turn := w.manualTurnNow("R-1", run, boardVisual{board: b})
	if turn == nil || turn.ask() != "order-1 is ready to build" {
		t.Fatalf("after dependency merge From you = %+v", turn)
	}
}

func TestReleaseReturnedTaskHeaderWaitsForRebuild(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		run := marshal.Run{State: marshal.Reviewing, Settings: marshal.Settings{WorkMode: mode},
			Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Returned}}}
		b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run}, nil)
		in := flowIn{hasRun: true, run: run, v: boardVisual{board: b}}
		if got, _ := flowState(in); got == "REVIEWING" {
			t.Errorf("%s header says %s with only a returned task", mode, got)
		}
	}
}

func TestReleaseWorkerStopStaysOnTask(t *testing.T) {
	w := quitTestWorkspace(t)
	err := errors.New("the worker stopped without changes to order-1. The worker said: missing slugify\n" + strings.Repeat("worker detail ", 40))
	w.noteManualRefusal("R-1", "order-1", true, err)
	w.recordCommandResult("/marshal build order-1", "", manualPlainError(err))
	if got := w.boardAnswerText(); got != "The worker stopped without changes to order-1. The worker said: missing slugify" {
		t.Errorf("worker stop answer: %q", got)
	}
	in, _ := manualIdleFlow(w, marshal.Returned)
	if got := flowTasks(in)[0].Waiting; got == nil || !strings.Contains(got.Label, "missing slugify") {
		t.Errorf("task stop reason = %+v", got)
	}
}

// Dogfood D10: while a hand-in's review ran, From you already said "is
// built: merge it · y merge". A task whose review runs has no owner step.
func TestManualReviewRunningOffersNoMerge(t *testing.T) {
	w := &Workspace{}
	_, run := manualIdleFlow(w, marshal.HandedIn)
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: time.Now()}, nil)
	// merge in the default edition, review in the governed one.
	if turn := w.manualTurnNow("R-1", run, boardVisual{board: b}); turn == nil || turn.task != "order-1" {
		t.Fatalf("idle hand-in turn = %+v, want its next step", turn)
	}
	b.ManualReviewing = map[string]bool{"order-1": true}
	if turn := w.manualTurnNow("R-1", run, boardVisual{board: b}); turn != nil && turn.task == "order-1" {
		t.Fatalf("turn offered while the review runs: %+v", turn)
	}
}

func TestSkippedExitKeepsManualAction(t *testing.T) {
	for _, reason := range []string{marshal.CheckSkippedReason, "checks skipped (--skip-tests)"} {
		t.Run(reason, func(t *testing.T) {
			log := recordActions(t)
			w := typingWorkspace(t)
			in, run := manualIdleFlow(w, marshal.HandedIn)
			step := in.manualTurn.step
			if reason == marshal.CheckSkippedReason {
				run.Tasks[0].OwnerCheckState, run.Tasks[0].OwnerCheckLine = marshal.OwnerCheckNotRun, reason
			} else {
				run.Tasks[0].OwnerCheckState = ""
				run.Tasks[0].HandInChecksOmitted = true
			}
			in.manualTurn = nil
			w.applyManualFlow(&in)
			if turn := in.manualTurn; turn == nil || turn.step != step || turn.checkFailed != "" || !strings.Contains(turn.ask(), "not run") || len(manualCheckFailedTasks(run)) != 0 {
				t.Errorf("%s: %+v", reason, turn)
			}
			w.setMarshalPanel(in.panel)
			c := newTypingClock(t)
			w.frameLinesFull(100, 30)
			at := c.now.Add(5 * time.Second)
			c.advance(at)
			w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'y', At: at})
			c.advance(at.Add(2 * time.Second))
			if got := log.String(); got != "" {
				t.Errorf("y alone dispatched %q", got)
			}
			w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter, At: c.now})
			if got := log.String(); !strings.Contains(got, "command /marshal "+step+" order-1") {
				t.Errorf("y dispatched %q", got)
			}
		})
	}
}

func TestDelayedRefusalExpiresAtRebuild(t *testing.T) {
	run := marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Returned, ResultCommit: "A", ReturnsByAgent: map[string]int{"worker": 1}}}}
	line := chatResultLine{task: "a", attempt: 1, commit: "A", inActivity: true}
	if line.obsolete(run) {
		t.Fatal("current return lost")
	}
	run.Tasks[0].State = marshal.Dispatched
	if !line.obsolete(run) || !(chatResultLine{task: "a", failed: true}).obsolete(run) {
		t.Fatal("rebuild still asks for recovery")
	}
	run.Tasks[0].State = marshal.HandedIn
	run.Tasks[0].ResultCommit = "B"
	line.refused = true
	if !line.obsolete(run) {
		t.Fatal("old refusal reached replacement")
	}
	run.Tasks[0].ResultCommit = "A"
	if !line.obsolete(run) {
		t.Fatal("old refusal reached later attempt of same commit")
	}
}

func TestUnreviewedHandInChoices(t *testing.T) {
	w := &Workspace{}
	in, run := manualIdleFlow(w, marshal.HandedIn)
	task := &run.Tasks[0]
	task.ReviewWait = &marshal.ReviewWait{Provider: "codex", Commit: task.ResultCommit, Attempt: app.MarshalReviewAttempt(*task), Reason: "could not run: marshal model JSON: invalid character 'r'"}
	in.manualTurn = w.manualTurnNow("R-1", run, in.v)
	q := attentionQueue{decisions: map[console.AttentionID]v2Decision{}}
	w.addWaiting(&q, in, vm.Board{})
	card := q.items[0].Card
	if !strings.HasPrefix(card.Title, "Not reviewed:") || strings.Contains(card.Title, "invalid character") || !strings.Contains(card.Title, "Codex") {
		t.Errorf("card %q", card.Title)
	}
	want := []string{"Review again", "Merge without a review", "Return with a note"}
	if !marshal.ManualSafeguardsOptional {
		want = []string{"Review again", "Return with a note"}
	}
	var labels []string
	for _, c := range card.Choices {
		labels = append(labels, c.Label)
	}
	if !slices.Equal(labels, want) {
		t.Errorf("actions %q", labels)
	}
	task.ReviewWait.Commit = "old"
	if strings.Contains(w.manualTurnNow("R-1", run, in.v).ask(), "Not reviewed") {
		t.Fatal("stale failure")
	}
}
