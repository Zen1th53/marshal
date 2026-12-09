package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// A build refused because its worker's harness was never checked says which
// provider and how to check it, and Home offers that check (not another
// provider's, and not "nothing" while a run is open).
func TestUncheckedProviderRefusalReachesTUIAndHome(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	refusal := fmt.Errorf("manual build: %w", &app.ProviderNotCheckedError{Provider: "codex"})
	w.recordCommandResult("/marshal build T1", "", refusal)
	out := w.GetUIState().LastOutput
	if !strings.Contains(out, "codex has not been checked yet") || strings.Contains(out, "tui-errors.log") || strings.Contains(out, "CONST_") {
		t.Fatalf("refusal shown as %q", out)
	}
	in := w.homeIn()
	if in.mustCheck != "codex" {
		t.Fatalf("Home check target = %q, want codex", in.mustCheck)
	}
	b := vm.Board{NowLine: vm.NowLine{FromYou: "nothing · next ask: final review before merge", FromYouOK: true}, Top: vm.TopBar{Run: "R-1"}}
	p := homePrimaryOf(b, in)
	if p.kind != "verify" || p.task != "codex" {
		t.Fatalf("Home primary = %+v, want the codex check", p)
	}
	if line, _ := homeFromYou(b, p); !strings.HasPrefix(line, "codex is not checked yet") {
		t.Fatalf("From you = %q", line)
	}
	// The same refusal crossing the local control boundary as text.
	w.firstUse.needCheck = ""
	w.recordCommandResult("/marshal build T1", "", errors.New((&app.ProviderNotCheckedError{Provider: "opencode"}).Error()))
	if got := w.homeIn().mustCheck; got != "opencode" {
		t.Fatalf("text refusal check target = %q", got)
	}
	// A check by any path (Providers v, a typed /harness verify) ends the offer.
	w.providerChecked("opencode")
	if got := w.homeIn().mustCheck; got != "" {
		t.Fatalf("offer kept after the check: %q", got)
	}
}

// The runtime's own Manual stage refusals reach the screen whole, even when
// long or naming a /marshal command; other errors keep the generic rule.
func TestManualStageRefusalShownPlainly(t *testing.T) {
	notKept := errors.New("the hand-in of T1 was not kept (task is rework); rebuild it with /marshal build T1")
	got := plainCommandError("/marshal build T1", manualPlainError(notKept))
	if !strings.HasPrefix(got, "The hand-in of T1 was not kept") || !strings.Contains(got, "/marshal build T1") {
		t.Fatalf("hand-in refusal shown as %q", got)
	}
	noChanges := errors.New("the worker stopped without changes to T1. The worker said: I could not find the file: main.c")
	if got := plainCommandError("/marshal build T1", manualPlainError(noChanges)); !strings.HasPrefix(got, "The worker stopped without changes to T1. The worker said: I could not find the file") {
		t.Fatalf("no-change refusal shown as %q", got)
	}
	other := errors.New("git merge: exit status 1")
	if manualPlainError(other) != other {
		t.Fatal("an unrelated error was relabelled")
	}
}

// A Manual stage is not cut off by the command lane's deadline; Ctrl+C
// (cancellation) still stops it.
func TestManualStageOutlivesCommandDeadline(t *testing.T) {
	deadline, cancelDeadline := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancelDeadline()
	<-deadline.Done()
	stopped := false
	ownerStop(deadline, func() { stopped = true })()
	if stopped {
		t.Fatal("the command deadline stopped a Manual stage")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	ownerStop(cancelled, func() { stopped = true })()
	if !stopped {
		t.Fatal("Ctrl+C did not stop a Manual stage")
	}
}

// A /marshal stage pressed again while it runs is not queued to race it.
func TestRepeatedRunningMarshalCommandIsDropped(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	label := "/marshal tasks"
	w.commandBusy.Store(true)
	w.commandRunning.Store(&label)
	w.queueCommand(context.Background(), label, func(context.Context) (string, error) { return "", nil })
	w.commandQueueMu.Lock()
	queued := len(w.commandQueue)
	w.commandQueueMu.Unlock()
	if queued != 0 {
		t.Fatalf("repeated %s queued %d times", label, queued)
	}
	w.queueCommand(context.Background(), "/marshal status", func(context.Context) (string, error) { return "", nil })
	w.commandQueueMu.Lock()
	queued = len(w.commandQueue)
	w.commandQueueMu.Unlock()
	if queued != 1 {
		t.Fatalf("another command was not queued: %d", queued)
	}
}

// An error chain the TUI cannot show whole still shows its plain cause.
func TestPlainCommandErrorShowsPlainCause(t *testing.T) {
	got := plainCommandError("/marshal build T1", errors.New("dispatch T1: the worker stopped without changes"))
	if want := "Build T1 didn't work: the worker stopped without changes. The details are in .marshal/logs/tui-errors.log."; got != want {
		t.Fatalf("plainCommandError = %q, want %q", got, want)
	}
}

// A Manual build shows as running while its command runs: a live lane on
// the task with the worker's provider, a footer note that says it builds;
// once it returns the lane goes away.
func TestManualBuildShowsRunningWorker(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	stop := w.trackManualBuild(nil, nil, "R-1", "codex", "build", "T1")
	if !w.manualBuildRunning("R-1") {
		t.Fatal("build not marked running")
	}
	workers := w.boardWorkers("R-1")
	if len(workers) != 1 || workers[0].TaskID != "T1" || !workers[0].Heartbeat {
		t.Fatalf("workers during build = %+v", workers)
	}
	board := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "T1", State: marshal.Queued}}}, Workers: workers, Now: time.Now()}, nil)
	if len(board.Lanes) != 1 || board.Lanes[0].State != boardmodel.LaneWorking {
		t.Fatalf("lanes during build = %+v", board.Lanes)
	}
	if other := w.boardWorkers("R-2"); len(other) != 0 {
		t.Fatalf("another run got the build's worker: %+v", other)
	}
	stop()
	if w.manualBuildRunning("R-1") || len(w.boardWorkers("R-1")) != 0 {
		t.Fatal("build still shown after it returned")
	}
	// Review and merge run no worker.
	w.trackManualBuild(nil, nil, "R-1", "codex", "review", "T1")()
	if w.manualBuild.Load() != nil {
		t.Fatal("review marked as a build")
	}
}

// After saving a goal in Manual nothing runs: the NOW line gives the owner
// the next step with no timer, and the header does not say PLANNING. While a
// stage this process runs is in flight, it says so; a second press waits.
func TestManualGoalNowLineAndRepeatedPress(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	w.manualModeSeen.Store(true)
	in := flowIn{goalGiven: true, now: time.Now(), goalSince: time.Now().Add(-time.Minute)}
	w.applyManualFlow(&in)
	if in.milestone == nil || in.milestone.Now != manualNextStep || !in.milestone.Since.IsZero() {
		t.Fatalf("idle Manual milestone = %+v", in.milestone)
	}
	if state, _ := flowState(in); state == "PLANNING" {
		t.Fatalf("idle Manual header = %q", state)
	}
	if stages := flowStages(in, taskCounts{}); stages[1].Note != "" {
		t.Fatalf("idle Manual stage counts time: %+v", stages[1])
	}

	stageCtx, release, refusal := w.beginManualStage(context.Background(), "tasks")
	if refusal != "" {
		t.Fatalf("first press refused: %q", refusal)
	}
	if _, _, again := w.beginManualStage(context.Background(), "tasks"); !strings.Contains(again, "planning the tasks") || !strings.Contains(again, "stop planning") || !strings.Contains(again, "/marshal stop") {
		t.Fatalf("second press = %q, want a wait that says how to cancel", again)
	}
	in = flowIn{goalGiven: true, now: time.Now()}
	w.applyManualFlow(&in)
	if in.milestone == nil || !strings.Contains(in.milestone.Now, "planning the tasks") || in.milestone.OwnerTurn {
		t.Fatalf("busy Manual milestone = %+v", in.milestone)
	}
	release()
	if stageCtx.Err() == nil {
		t.Fatal("release left the stage context running")
	}
	// D2-2: the owner stops a plan that is still being made.
	stageCtx, release, refusal = w.beginManualStage(context.Background(), "tasks")
	if refusal != "" {
		t.Fatalf("press after release refused: %q", refusal)
	}
	if reply, ok := w.stopManualStage(); !ok || reply != "Stopped planning the tasks; nothing from it is saved. Give your next order." || stageCtx.Err() == nil {
		t.Fatalf("stop = %q, %v, ctx %v", reply, ok, stageCtx.Err())
	}
	if _, ok := w.stopManualStage(); ok {
		t.Fatal("a second stop found a stage")
	}
	release()
	if _, _, refusal := w.beginManualStage(context.Background(), "tasks"); refusal != "" {
		t.Fatalf("press after stop refused: %q", refusal)
	}

	// Auto mode is untouched.
	w.manualModeSeen.Store(false)
	in = flowIn{goalGiven: true, now: time.Now()}
	w.applyManualFlow(&in)
	if in.milestone != nil {
		t.Fatalf("Auto milestone changed: %+v", in.milestone)
	}
}

// Stages a Manual run passed without the owner asking show as skipped (–),
// not done (✓); Auto keeps them done.
func TestManualSkippedStages(t *testing.T) {
	if marshal.ManualSafeguardsOptional {
		pending := flowIn{manual: true, goalGiven: true, archRev: 1,
			milestone: &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, OwnerTurn: true}}}
		stages := flowStages(pending, taskCounts{})
		if stages[1].State == "done" || stages[2].State == "done" || nextAsk(pending) != "" {
			t.Fatalf("waiting Manual architecture inferred other stages: %+v, next %q", stages, nextAsk(pending))
		}
	}
	run := marshal.Run{State: marshal.Approved, Tasks: []marshal.Task{{PlanTaskID: "T1", State: marshal.Queued}}}
	in := flowIn{hasRun: true, run: run, manual: true}
	stages := flowStages(in, taskCounts{queued: 1, total: 1})
	for i, want := range map[int]string{0: "done", 1: "skipped", 2: "skipped", stageArch: "skipped", stageTasks: "done", stageBuild: "current"} {
		if stages[i].State != want {
			t.Fatalf("stage %s = %q, want %q", stages[i].Name, stages[i].State, want)
		}
	}
	line := runWorkLines(boardVisual{}, vm.Board{Plan: vm.Plan{Stages: stages}}, time.Now())[1].text
	if !strings.Contains(line, "– arch") || strings.Contains(line, "✓ arch") {
		t.Fatalf("stage line = %q", line)
	}
	in.run.Pack = &marshal.PlanPack{Requirements: "R1"}
	in.archRev = 1
	if stages := flowStages(in, taskCounts{queued: 1, total: 1}); stages[1].State != "done" || stages[stageArch].State != "done" {
		t.Fatalf("asked-for stages = %+v", stages)
	}
	in.manual = false
	in.run.Pack, in.archRev = nil, 0
	if stages := flowStages(in, taskCounts{queued: 1, total: 1}); stages[stageArch].State != "done" {
		t.Fatalf("Auto stage = %+v", stages[stageArch])
	}
}
