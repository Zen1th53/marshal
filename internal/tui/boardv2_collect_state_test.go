package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const settledRunID = "RUN-1797000000000000000"

// settledBoard is the Board both screens draw for this run, collected the
// way they collect it.
func settledBoard(t *testing.T, run marshal.Run, evs []events.Event, prepare func(*Workspace)) vm.Board {
	t.Helper()
	w := consoleSnapshotWorkspace(t)
	t.Cleanup(func() { v2Cards.Delete(w); w.Close() })
	w.manualModeSeen.Store(run.Settings.EffectiveWorkMode() == marshal.WorkModeManual)
	p := newMarshalPanel(settledRunID, "claude", run, "")
	p.Board = boardmodel.Project(boardmodel.Snapshot{RunID: settledRunID, Run: run}, evs)
	w.setMarshalPanel(p)
	if prepare != nil {
		prepare(w)
	}
	return w.boardV2()
}

// settledHeaderWord is the run's word in the classic header.
func settledHeaderWord(t *testing.T, run marshal.Run) (word string) {
	settledBoard(t, run, nil, func(w *Workspace) {
		_, word, _ = boardVisual{board: w.boardWithLiveReviews(w.marshalPanel())}.runWord()
	})
	return word
}

func stageNamed(t *testing.T, b vm.Board, name string) vm.Stage {
	t.Helper()
	for _, s := range b.Plan.Stages {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no stage %q in %+v", name, b.Plan.Stages)
	return vm.Stage{}
}

func wantStages(t *testing.T, b vm.Board, want map[string]string) {
	t.Helper()
	for name, state := range want {
		if s := stageNamed(t, b, name); s.State != state {
			t.Errorf("%s is %q (%s), want %q", name, s.State, s.Note, state)
		}
	}
}

// A run closed without delivery ticks only what happened.
func TestSettledClosedRunStages(t *testing.T) {
	for _, c := range []struct {
		name  string
		tasks []marshal.TaskState
		want  map[string]string
	}{
		{"stopped in the build", []marshal.TaskState{marshal.Dispatched}, map[string]string{"build": "todo", "review": "todo", "merge": "todo", "arch": "todo"}},
		{"built", []marshal.TaskState{marshal.HandedIn}, map[string]string{"build": "done", "review": "todo", "merge": "todo"}},
		{"one of two merged", []marshal.TaskState{marshal.Merged, marshal.Dispatched}, map[string]string{"build": "todo", "review": "todo", "merge": "todo"}},
		{"merged", []marshal.TaskState{marshal.Merged}, map[string]string{"build": "done", "review": "done", "merge": "todo"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := flowRun(marshal.Closed, len(c.tasks), 0, 0)
			run.DeliveryKind = app.DeliveryNotDelivered
			for i, state := range c.tasks {
				run.Tasks[i].State = state
			}
			b := settledBoard(t, run, nil, nil)
			wantStages(t, b, c.want)
			if got := vm.ProjectConsole(b).Run; got != vm.RunUndelivered {
				t.Errorf("run is %q", got)
			}
		})
	}
	b := settledBoard(t, flowRun(marshal.Closed, 2, 2, 0), nil, nil)
	wantStages(t, b, map[string]string{"arch": "done", "build": "done", "review": "done", "merge": "done"})
}

// The record says "merging" until its next transition. A finished merge is
// not one in progress, and the tasks still building are not built.
func TestSettledMergingState(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
		t.Run(string(mode), func(t *testing.T) {
			run := flowRun(marshal.Merging, 2, 1, 1)
			run.Settings.WorkMode = mode
			b := settledBoard(t, run, nil, nil)
			if b.Top.State == "MERGING" {
				t.Error("a finished merge is still shown")
			}
			if word := settledHeaderWord(t, run); word == "merging" {
				t.Error("the classic header still says merging")
			}
			wantStages(t, b, map[string]string{"build": "current", "merge": "todo"})
			if s := stageNamed(t, b, "review"); s.State == "done" {
				t.Errorf("review ticked: %+v", s)
			}
			run.Operation = &marshal.LifecycleOperation{Kind: "merge", TaskID: "T02"}
			if b = settledBoard(t, run, nil, nil); b.Top.State != "MERGING" {
				t.Errorf("a merge in progress reads %q", b.Top.State)
			}
			if word := settledHeaderWord(t, run); word != "merging" {
				t.Errorf("a merge in progress reads %q in the classic header", word)
			}
		})
	}
	manual := flowRun(marshal.Merging, 2, 1, 1)
	manual.Settings.WorkMode = marshal.WorkModeManual
	if b := settledBoard(t, manual, nil, func(w *Workspace) { w.manualMerging = map[string]int{settledRunID: 1} }); b.Top.State != "MERGING" {
		t.Errorf("a Manual merge in progress reads %q", b.Top.State)
	}
	run := flowRun(marshal.Merging, 2, 1, 0)
	run.Tasks[1].State = marshal.Accepted
	if b := settledBoard(t, run, nil, nil); b.Top.State != "MERGING" {
		t.Errorf("Auto with an accepted task reads %q", b.Top.State)
	}
}

// A run paused after one of its merges has not reached the last stage.
func TestSettledPausedAfterMerge(t *testing.T) {
	run := flowRun(marshal.AwaitingUser, 2, 1, 1)
	run.Pause = &marshal.Pause{Reason: "stopped", TaskID: "T02", ResumeState: marshal.Merging}
	b := settledBoard(t, run, nil, nil)
	wantStages(t, b, map[string]string{"build": "current", "merge": "todo"})
	if s := stageNamed(t, b, "review"); s.State == "done" {
		t.Errorf("review ticked: %+v", s)
	}
	if run.Pause.ResumeState != marshal.Merging {
		t.Error("the stored pause was changed")
	}
	run.Tasks[1].State = marshal.Accepted
	wantStages(t, settledBoard(t, run, nil, nil), map[string]string{"build": "done", "review": "done", "merge": "current"})
}

// The architecture is ticked once the owner accepted it, not while the
// build goes on without the answer.
func TestSettledArchitectureTick(t *testing.T) {
	run := flowRun(marshal.Dispatching, 1, 0, 1)
	wait := func(w *Workspace) {
		w.gates.contract = &gateContract{ID: "architecture", Revision: 2, Digest: "contract-2"}
		openReviewForTest(t, w, "contract-2")
	}
	b := settledBoard(t, run, nil, wait)
	if s := stageNamed(t, b, "arch"); s.State != "current" || s.Note != "rev 2 waits for your Accept" {
		t.Errorf("architecture while the Accept waits: %+v", s)
	}
	wantStages(t, b, map[string]string{"build": "current"})
	b = settledBoard(t, run, nil, func(w *Workspace) {
		w.gates.contract = &gateContract{ID: "architecture", Revision: 2, Digest: "contract-2"}
	})
	if s := stageNamed(t, b, "arch"); s.State != "current" || s.Note != "rev 2 review not open" {
		t.Errorf("architecture without an open review: %+v", s)
	}
	b = settledBoard(t, run, nil, nil)
	wantStages(t, b, map[string]string{"arch": "done"})
}

func closedEvent(data map[string]any) []events.Event {
	return []events.Event{{Sequence: 1, RunID: settledRunID, Type: events.EventTypeMarshalRunClosed, At: flowNow, Data: data}}
}

// Only the close's own record makes an Auto delivery checked.
func TestSettledAutoDeliveryChecked(t *testing.T) {
	passed := map[string]any{"owner_delivery": true, "target": "main", "final_check": "passed"}
	for _, c := range []struct {
		name string
		edit func(*marshal.Run)
		data map[string]any
		want vm.RunState
	}{
		{"passed", nil, passed, vm.RunDoneChecked},
		{"no record", nil, map[string]any{"owner_delivery": true, "target": "main"}, vm.RunDoneUnchecked},
		{"checks only", func(r *marshal.Run) { r.DeliveryKind = "delivered-checks-only" }, passed, vm.RunDoneUnchecked},
		{"skipped checks", func(r *marshal.Run) { r.FinalCheckSkipped = true }, passed, vm.RunDoneUnchecked},
		{"owner exception", func(r *marshal.Run) { r.OwnerDeliveryException = "head" }, passed, vm.RunDoneUnchecked},
		{"not delivered", func(r *marshal.Run) { r.DeliveryKind = app.DeliveryNotDelivered }, passed, vm.RunUndelivered},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := flowRun(marshal.Closed, 1, 1, 0)
			if c.edit != nil {
				c.edit(&run)
			}
			f := webboard.FromBoard(settledBoard(t, run, closedEvent(c.data), nil))
			if f.Console.Run != string(c.want) {
				t.Fatalf("run is %q, want %q", f.Console.Run, c.want)
			}
		})
	}
}

// "What next?" belongs to the finished run. A question does not.
func TestSettledRequestOutranksDone(t *testing.T) {
	run := flowRun(marshal.Closed, 1, 1, 0)
	next := func(w *Workspace) { w.next.card = &nextCard{RunID: settledRunID, Done: 1, Total: 1, At: flowNow} }
	if c := vm.ProjectConsole(settledBoard(t, run, nil, next)); c.Run != vm.RunDoneUnchecked || c.Attention == nil {
		t.Fatalf("what next: %+v", c)
	}
	ask := func(w *Workspace) {
		next(w)
		w.ask.card = &askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Continue?"}
	}
	c := vm.ProjectConsole(settledBoard(t, run, nil, ask))
	if c.Run != vm.RunNeedsYou {
		t.Fatalf("a question over a finished run: %+v", c)
	}
	if n, exact := c.Attention.Waiting(); n != 2 || !exact {
		t.Fatalf("%d wait (exact %t), want 2", n, exact)
	}
}

// The same after the finished run became the last one, which reads READY.
func TestSettledRequestOutranksLastRun(t *testing.T) {
	w := consoleSnapshotWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	run := flowRun(marshal.Closed, 1, 1, 0)
	w.lastRun.Store(&finishedRun{panel: newMarshalPanel(settledRunID, "claude", run, ""), revision: 1})
	if b := w.boardV2(); !b.LastRun || vm.ProjectConsole(b).Run != vm.RunDoneUnchecked {
		t.Fatalf("last run %t, %+v", b.LastRun, vm.ProjectConsole(b))
	}
	w.ask.card = &askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Continue?"}
	if b := w.boardV2(); !b.LastRun || vm.ProjectConsole(b).Run != vm.RunNeedsYou {
		t.Fatalf("a question over the last run: %t, %+v", b.LastRun, vm.ProjectConsole(b))
	}
}

// Two cards wait: the same number in the inbox, on the Web and in Waiting.
func TestSettledWaitingCount(t *testing.T) {
	b := settledBoard(t, flowRun(marshal.Verifying, 1, 1, 0), nil, func(w *Workspace) {
		w.change.card = &changeCard{runID: settledRunID, running: 1}
		w.ask.card = &askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Continue?"}
	})
	n, exact := vm.ProjectConsole(b).Attention.Waiting()
	f := webboard.FromBoard(b)
	if !exact || n != 2 || b.Top.Inbox != n || f.Console.Attention.Remaining == nil || *f.Console.Attention.Remaining+1 != n {
		t.Fatalf("waiting %d (exact %t), inbox %d, Web %+v", n, exact, b.Top.Inbox, f.Console.Attention)
	}
}

// The run names its own goal, not a newer one, and never a secret.
func TestSettledRunGoal(t *testing.T) {
	run := flowRun(marshal.Dispatching, 1, 0, 1)
	run.GoalBinding = "Build a leap year tool\nwith tests"
	b := settledBoard(t, run, nil, func(w *Workspace) {
		w.mu.Lock()
		w.state.Goal = model.GoalContract{ID: "newer", OriginalRequest: "Something else"}
		w.mu.Unlock()
	})
	if b.Plan.Goal != "Build a leap year tool" || b.Plan.Title != "1 task" {
		t.Fatalf("goal %q, title %q", b.Plan.Goal, b.Plan.Title)
	}
}

// A planning reply does not stay on screen once the work it asked about
// has begun.
func TestSettledPlanningReply(t *testing.T) {
	approved := []events.Event{{Sequence: 1, RunID: settledRunID, Type: events.EventTypeMarshalPlanApproved, At: flowNow}}
	say := func(at time.Time, answered bool) func(*Workspace) {
		return func(w *Workspace) {
			w.marshalSaid.Store(&marshalSaid{text: "Reply confirm all to go on.", at: at, answered: answered})
		}
	}
	auto := flowRun(marshal.Dispatching, 1, 0, 1)
	if b := settledBoard(t, auto, approved, say(flowNow.Add(-time.Minute), true)); b.MarshalSays.Text != "" {
		t.Errorf("a planning reply during the build: %+v", b.MarshalSays)
	}
	if b := settledBoard(t, auto, approved, say(flowNow.Add(time.Minute), true)); b.MarshalSays.Text == "" {
		t.Error("a reply about the running build is gone")
	}
	draft := flowRun(marshal.Drafting, 1, 0, 0)
	if b := settledBoard(t, draft, nil, func(w *Workspace) {
		say(flowNow, true)(w)
		w.req.confirmed = &[8]string{"goal"}
	}); b.MarshalSays.Text != "" {
		t.Errorf("a planning reply over the drafted run: %+v", b.MarshalSays)
	}
	manual := auto
	manual.Settings.WorkMode = marshal.WorkModeManual
	if b := settledBoard(t, manual, approved, say(flowNow.Add(-time.Minute), true)); b.MarshalSays.Text == "" {
		t.Error("Manual lost its conversation")
	}

	// Between the confirmation and the run.
	w := consoleSnapshotWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	w.mu.Lock()
	w.state.Goal = model.GoalContract{ID: "goal", OriginalRequest: "Build it", CreatedAt: flowNow.Add(-time.Hour)}
	w.mu.Unlock()
	say(flowNow, true)(w)
	if w.boardV2().MarshalSays.Text == "" {
		t.Error("the reply is gone before the requirements are confirmed")
	}
	w.req.confirmed = &[8]string{"goal"}
	if s := w.boardV2().MarshalSays; s.Text != "" {
		t.Errorf("still asks for the confirmation: %+v", s)
	}
}
