//go:build linux

package tui

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// flowWith is the flow input for run projected with evs and workers.
func flowWith(run marshal.Run, evs []events.Event, workers []boardmodel.Worker) flowIn {
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Workers: workers, Now: flowNow}, evs)
	p := &MarshalPanel{RunID: "R-1", Provider: "claude", State: run.State, Board: b, run: run}
	return flowIn{now: flowNow, hasRun: true, panel: p, run: run, v: boardVisual{board: b, now: flowNow}}
}

// U3: two background messages repeated every 30 s for nine minutes are two
// Activity rows with their counts, not 36 rows that push everything else
// out; the same message after a quiet gap longer than the window is a new row.
func TestFlowActivityFoldsRepeatedNotes(t *testing.T) {
	var n boardNotes
	start := flowNow.Add(-30 * time.Minute)
	queued := "Marshal decision queued: chat input is not empty or ready."
	memory := "The Marshal did not review a memory imported from an earlier chat."
	at := start
	for range 18 {
		n.fold(queued, false, at)
		n.fold(memory, false, at.Add(time.Second))
		at = at.Add(30 * time.Second)
	}
	n.fold("Owner instruction recorded.", false, at)
	n.fold(queued, false, at.Add(11*time.Minute))
	in := flowIn{now: flowNow, notes: n.folded}
	got := flowActivity(in)
	if len(got) != 4 {
		t.Fatalf("activity = %+v, want 4 rows", got)
	}
	if got[0].Text != noteSummary(queued) || got[0].Count != 1 {
		t.Fatalf("newest row = %+v, want the queued note again after the gap, count 1", got[0])
	}
	var folded int
	for _, e := range got {
		if e.Count == 18 {
			folded++
			if !e.Last.After(e.At) {
				t.Fatalf("folded row %+v has no later Last", e)
			}
		}
	}
	if folded != 2 {
		t.Fatalf("activity = %+v, want both repeated notes folded ×18", got)
	}
	if got[1].Kind != "note" || got[len(got)-1].Kind != "memory" && got[len(got)-2].Kind != "memory" {
		t.Fatalf("kinds = %+v, want note and memory rows", got)
	}
}

// addNote feeds the fold even for a message equal to the newest, which the
// classic list drops.
func TestAddNoteCountsEveryRepeat(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	for range 3 {
		w.addNote("Marshal decision queued.", false)
	}
	f := w.foldedNotes()
	if len(f) != 1 || f[0].Count != 3 {
		t.Fatalf("folded = %+v, want one note ×3", f)
	}
	if len(w.noteList()) != 1 {
		t.Fatalf("classic notes = %+v, want one", w.noteList())
	}
}

// Run events fold too: the same kind and text within ten minutes is one row.
func TestFoldEventsWindow(t *testing.T) {
	evs := []vm.Event{
		{At: flowNow.Add(-20 * time.Minute), Kind: "signal", Text: "agy-4 slow heartbeat"},
		{At: flowNow.Add(-15 * time.Minute), Kind: "signal", Text: "agy-4 slow heartbeat"},
		{At: flowNow.Add(-6 * time.Minute), Kind: "signal", Text: "agy-4 slow heartbeat"},
		{At: flowNow.Add(-5 * time.Minute), Kind: "merge", Text: "T08 merged"},
		{At: flowNow.Add(-7 * time.Minute), Kind: "review", Text: "agy-4 slow heartbeat"},
	}
	got := foldEvents(evs, foldWindow, 32)
	if len(got) != 3 {
		t.Fatalf("rows = %+v, want 3", got)
	}
	if got[0].Kind != "merge" || got[1].Kind != "signal" || got[1].Count != 3 || !got[1].Last.Equal(flowNow.Add(-6*time.Minute)) {
		t.Fatalf("rows = %+v, want merge then signal ×3 last at -6m", got)
	}
}

func TestFlowActivityFromRunEvents(t *testing.T) {
	run := flowRun(marshal.Dispatching, 2, 1, 1)
	evs := []events.Event{
		{Sequence: 1, RunID: "R-1", Type: events.EventTypeMarshalPlanApproved, At: flowNow.Add(-time.Hour), Data: map[string]any{"plan_version": int64(1)}},
		{Sequence: 2, RunID: "R-1", TaskID: "T01", Type: events.EventTypeMarshalTaskMerged, At: flowNow.Add(-time.Minute)},
	}
	got := flowActivity(flowWith(run, evs, nil))
	if len(got) != 2 || got[0].Kind != "merge" || got[0].Text != "T01 merged" || got[1].Kind != "plan" || !strings.HasPrefix(got[1].Text, "plan approved") {
		t.Fatalf("activity = %+v", got)
	}
}

// A line of the run says which event it is, and which task and branch it is
// about; a note of the Board says none of it.
func TestFlowActivityNamesItsTask(t *testing.T) {
	run := flowRun(marshal.Dispatching, 2, 1, 1)
	run.Tasks[0].Branch = "marshal/r1/t01"
	in := flowWith(run, []events.Event{
		{Sequence: 1, RunID: "R-1", Type: events.EventTypeMarshalPlanApproved, At: flowNow.Add(-time.Hour)},
		{Sequence: 2, RunID: "R-1", TaskID: run.Tasks[0].PlanTaskID, Type: events.EventTypeMarshalTaskMerged, At: flowNow.Add(-time.Minute)},
	}, nil)
	in.notes = []foldedNote{{Text: "a note", First: flowNow, Last: flowNow, Count: 1}}
	got := flowActivity(in)
	if len(got) != 3 {
		t.Fatalf("activity = %+v", got)
	}
	for i, want := range []console.PanelFields{{}, {ID: "e2", Task: run.Tasks[0].PlanTaskID, Branch: "marshal/r1/t01"}, {ID: "e1"}} {
		if f := consoleEventFields(got[i]); f != want {
			t.Errorf("%q: %+v, want %+v", got[i].Text, f, want)
		}
	}
}

// The status line says that no place is free when the most workers that can
// run now do run, so a provider's own limit counts.
func TestWorkerPlacesFollowTheProvidersOfTheOpenTasks(t *testing.T) {
	tasks := func(workers ...string) (rows []boardmodel.TaskRow) {
		for _, w := range workers {
			rows = append(rows, boardmodel.TaskRow{ID: "T", Worker: w, State: boardmodel.TaskWorking})
		}
		return rows
	}
	in := flowIn{limits: map[string]int{"claude": 4, "codex": 2, "agy": 0}, globalCap: 5}
	for _, tc := range []struct {
		tasks []boardmodel.TaskRow
		want  int
	}{
		{tasks("claude", "claude"), 4},
		{tasks("claude", "codex"), 5},
		{tasks("codex"), 2},
		{append(tasks("codex"), boardmodel.TaskRow{ID: "D", Worker: "claude", State: boardmodel.TaskMerged}), 2},
		{tasks("codex", ""), 5},
		{tasks("codex", "agy"), 5},
		{nil, 5},
	} {
		in.v.board.Tasks = tc.tasks
		if got := workerPlaces(in); got != tc.want {
			t.Errorf("%+v: %d, want %d", tc.tasks, got, tc.want)
		}
	}
	in.v.board.Tasks, in.v.board.Lanes = tasks("codex"), []boardmodel.Lane{{Provider: "claude"}}
	if got := workerPlaces(in); got != 5 {
		t.Errorf("a worker of another provider still runs: %d", got)
	}
}

// Run events come back from the store in UTC and notes are stamped in local
// time. Activity orders them by instant, not by wall clock, and the rendered
// rows show local time throughout.
func TestFlowActivityMixedZonesOrderAndLocalClock(t *testing.T) {
	plus5 := time.FixedZone("UTC+5", 5*3600)
	prev := time.Local
	time.Local = plus5
	t.Cleanup(func() { time.Local = prev })
	utc := func(h, m int) time.Time { return time.Date(2026, 11, 21, h, m, 0, 0, time.UTC) }
	local := func(h, m int) time.Time { return time.Date(2026, 11, 21, h, m, 0, 0, plus5) }

	run := flowRun(marshal.Dispatching, 3, 0, 3)
	evs := []events.Event{
		{Sequence: 1, RunID: "R-1", TaskID: "T02", Type: events.EventTypeMarshalEscalated, At: utc(6, 53)},
		{Sequence: 2, RunID: "R-1", TaskID: "T03", Type: events.EventTypeMarshalTaskDispatched, At: utc(6, 54)},
		{Sequence: 3, RunID: "R-1", TaskID: "T03", Type: events.EventTypeMarshalTaskAccepted, At: utc(6, 57)},
	}
	in := flowWith(run, evs, nil)
	var n boardNotes
	n.fold("Task T03 completed", false, local(11, 55))
	n.fold("Marshal decision requested", false, local(11, 56))
	n.fold("Owner note", false, local(11, 52))
	in.notes = n.folded
	got := flowActivity(in)
	wantText := []string{"T03 accepted", "Marshal decision requested", "Task T03 completed", "T03 started", "T02 stuck", "Owner note"}
	if len(got) != len(wantText) {
		t.Fatalf("activity = %+v, want %d rows", got, len(wantText))
	}
	for i, w := range wantText {
		if !strings.HasPrefix(got[i].Text, w) {
			t.Fatalf("row %d = %q, want %q; rows %+v", i, got[i].Text, w, got)
		}
		if i > 0 && got[i].Last.After(got[i-1].Last) {
			t.Fatalf("row %d (%v) is newer than row %d (%v)", i, got[i].Last, i-1, got[i-1].Last)
		}
	}
}

// FromYou is never empty: "nothing" with the next ask when nothing waits,
// otherwise the first thing that waits and how many more.
func TestFlowFromYouDerivation(t *testing.T) {
	next := "final review before merge"
	if editionExtreme {
		next = "delivery after the final check"
	}
	planning := "nothing · next ask: plan approval"
	if editionExtreme {
		planning = "nothing" // Auto approves its own plan
	}
	t.Run("no run, no goal", func(t *testing.T) {
		got, ok := fromYou(flowIn{now: flowNow})
		if got != "nothing" || !ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
	})
	t.Run("running, close not authorized", func(t *testing.T) {
		in := flowWith(flowRun(marshal.Dispatching, 3, 1, 1), nil, nil)
		got, ok := fromYou(in)
		if got != "nothing · next ask: "+next || !ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
	})
	t.Run("owner accepts tasks", func(t *testing.T) {
		run := flowRun(marshal.Dispatching, 3, 1, 1)
		run.Settings.AcceptanceMode = marshal.AcceptUser
		if got := nextAsk(flowWith(run, nil, nil)); got != "task acceptance" {
			t.Fatalf("next ask = %q", got)
		}
	})
	t.Run("inbox decision and blocked chat", func(t *testing.T) {
		in := flowWith(flowRun(marshal.Dispatching, 3, 1, 1), nil, nil)
		in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "network", Object: "api.github.com", TaskID: "T02"})}
		in.chatBlocked = 1
		got, ok := fromYou(in)
		if got != "T02: allow network access to api.github.com" || ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
		ib := flowInbox(in)
		if ib.Count != 1 || len(ib.Lines) != 1 || ib.Next != next {
			t.Fatalf("inbox = %+v, want the one decision; the blocked chat is not an inbox item", ib)
		}
	})
	t.Run("blocked chat alone", func(t *testing.T) {
		in := flowWith(flowRun(marshal.Dispatching, 3, 1, 1), nil, nil)
		in.chatBlocked = 2
		if got, ok := fromYou(in); got != "send or clear your unsent text in the Marshal chat" || ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
	})
	t.Run("paused run", func(t *testing.T) {
		run := flowRun(marshal.AwaitingUser, 3, 1, 0)
		run.Pause = &marshal.Pause{Reason: "T02 needs a decision", Resolutions: []string{"/marshal resume"}, Action: marshal.PauseResume, ResumeState: marshal.Dispatching}
		in := flowWith(run, nil, nil)
		got, ok := fromYou(in)
		if got != "run paused: T02 needs a decision" || ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
		if s, tone := flowState(in); s != "YOUR TURN" || tone != vm.ToneWarn {
			t.Fatalf("state = %s %s", s, tone)
		}
	})
	t.Run("user paused", func(t *testing.T) {
		in := flowWith(flowRun(marshal.Dispatching, 3, 1, 1), nil, nil)
		in.v.board.Run.UserPaused = true
		if got, ok := fromYou(in); got != "run stopped: You stopped the run." || ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
	})
	t.Run("planning, owner's turn", func(t *testing.T) {
		in := flowIn{now: flowNow, goalGiven: true, milestone: &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "accept the architecture in the browser", OwnerTurn: true}}}
		if got, ok := fromYou(in); got != "accept the architecture in the browser" || ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
		if s, _ := flowState(in); s != "YOUR TURN" {
			t.Fatalf("state = %s", s)
		}
	})
	t.Run("planning, Marshal's turn", func(t *testing.T) {
		in := flowIn{now: flowNow, goalGiven: true, milestone: &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageTasks, Now: "planning the tasks"}}}
		if got, ok := fromYou(in); got != planning || !ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
	})
	t.Run("architecture accepted by the owner, not applied yet", func(t *testing.T) {
		in := flowIn{now: flowNow, goalGiven: true, milestone: &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "applying the architecture you accepted", Applying: true}}}
		if got, ok := fromYou(in); got != planning || !ok {
			t.Fatalf("from you = %q %v", got, ok)
		}
		if st := stageStates(flowStages(in, taskCounts{})); !strings.Contains(st, "*arch") {
			t.Fatalf("stages = %s", st)
		}
	})
}

func stageStates(st []vm.Stage) string {
	var b strings.Builder
	for _, s := range st {
		mark := map[string]string{"done": "+", "current": "*", "todo": "."}[s.State]
		b.WriteString(mark + s.Name)
		if s.Note != "" {
			b.WriteString("(" + s.Note + ")")
		}
		b.WriteString(" ")
	}
	return strings.TrimSpace(b.String())
}

// The Plan pipeline follows the planning milestone before a run exists and
// the run's state after.
func TestFlowStageMapping(t *testing.T) {
	since := flowNow.Add(-4 * time.Minute)
	cases := []struct {
		name string
		in   flowIn
		want string
	}{
		{"design milestone", flowIn{now: flowNow, goalGiven: true, milestone: &planningMark{PlanningMilestone: app.PlanningMilestone{Step: 2, Now: "drafting the design"}, Since: since}},
			"+goal +reqs *design(4m) .arch .tasks .build .review .merge"},
		{"planning after accept", flowIn{now: flowNow, planning: true, archRev: 1, archAccepted: true},
			"+goal +reqs +design +arch(rev 1) *tasks .build .review .merge"},
		{"drafted run", flowWith(flowRun(marshal.Drafting, 4, 0, 0), nil, nil),
			"+goal +reqs +design +arch *tasks .build .review .merge"},
		{"building", flowWith(flowRun(marshal.Dispatching, 12, 5, 4), nil, nil),
			"+goal +reqs +design +arch +tasks *build(5/12) .review .merge"},
		{"all in review", flowWith(func() marshal.Run {
			r := flowRun(marshal.Dispatching, 3, 1, 0)
			r.Tasks[1].State, r.Tasks[2].State = marshal.HandedIn, marshal.HandedIn
			return r
		}(), nil, nil), "+goal +reqs +design +arch +tasks +build(1/3) *review(2 in review) .merge"},
		{"verifying", flowWith(flowRun(marshal.Verifying, 2, 2, 0), nil, nil),
			"+goal +reqs +design +arch +tasks +build(2/2) +review *merge(final check)"},
		{"closed", flowWith(flowRun(marshal.Closed, 2, 2, 0), nil, nil),
			"+goal +reqs +design +arch +tasks +build(2/2) +review +merge"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := stageStates(flowPlan(c.in).Stages); got != c.want {
				t.Fatalf("stages\n got %s\nwant %s", got, c.want)
			}
		})
	}
	if p := flowPlan(flowIn{now: flowNow}); p.Stages != nil {
		t.Fatalf("no goal, no run: plan = %+v, want empty", p)
	}
}

// Counts, ETA, throughput and rework come from the run's tasks and events.
func TestFlowPlanCountsAndRates(t *testing.T) {
	run := flowRun(marshal.Dispatching, 6, 2, 2)
	run.Tasks[4].State = marshal.Returned
	run.Tasks[4].ReturnsByAgent = map[string]int{"claude": 1}
	evs := []events.Event{
		{Sequence: 1, RunID: "R-1", Type: events.EventTypeMarshalPlanApproved, At: flowNow.Add(-2 * time.Hour)},
		{Sequence: 2, RunID: "R-1", TaskID: "T01", Type: events.EventTypeMarshalTaskDispatched, At: flowNow.Add(-50 * time.Minute)},
		{Sequence: 3, RunID: "R-1", TaskID: "T02", Type: events.EventTypeMarshalTaskDispatched, At: flowNow.Add(-50 * time.Minute)},
		{Sequence: 4, RunID: "R-1", TaskID: "T01", Type: events.EventTypeMarshalTaskMerged, At: flowNow.Add(-30 * time.Minute)},
		{Sequence: 5, RunID: "R-1", TaskID: "T02", Type: events.EventTypeMarshalTaskMerged, At: flowNow.Add(-2 * time.Minute)},
		{Sequence: 6, RunID: "R-1", TaskID: "T02", Type: events.EventTypeMarshalUsageCharged, At: flowNow.Add(-2 * time.Minute), Data: map[string]any{"usage_known": true, "usage_units": int64(1900000)}},
	}
	workers := []boardmodel.Worker{
		{ID: "claude-1", Provider: "claude", TaskID: "T03", Heartbeat: true, Started: flowNow.Add(-10 * time.Minute), Beat: flowNow},
		{ID: "claude-2", Provider: "claude", TaskID: "T04", Heartbeat: true, Started: flowNow.Add(-10 * time.Minute), Beat: flowNow},
	}
	p := flowPlan(flowWith(run, evs, workers))
	if p.Done != 2 || p.Active != 2 || p.Waiting != 2 || p.Total != 6 {
		t.Fatalf("counts = %d/%d/%d/%d", p.Done, p.Active, p.Waiting, p.Total)
	}
	// T01 took 20m, T02 48m: 34m on average, 4 tasks left on 2 lanes.
	if want := 34 * time.Minute * 4 / 2; p.ETA != want {
		t.Fatalf("eta = %s, want %s", p.ETA, want)
	}
	if len(p.Throughput) != 12 || p.Throughput[11] != 1 || p.Throughput[5] != 1 || p.MergedPerHr != 2 {
		t.Fatalf("throughput = %v, %d/h", p.Throughput, p.MergedPerHr)
	}
	if p.Reworked != 1 || p.Tokens != 1900000 || p.Title != "6 tasks" || !strings.HasPrefix(p.Accepted, "accepted rev 1 · ") {
		t.Fatalf("plan = %+v", p)
	}
	if p := flowPlan(flowWith(flowRun(marshal.Dispatching, 3, 0, 1), nil, nil)); p.ETA != 0 {
		t.Fatalf("eta with nothing merged = %s, want 0 (unknown)", p.ETA)
	}
}

// Lanes follow the heartbeats: a beat older than 60 s is stale, its age
// and the lane's elapsed time are kept, the selected lane is marked.
func TestFlowLanesStaleness(t *testing.T) {
	run := flowRun(marshal.Dispatching, 3, 0, 2)
	run.Tasks[0].WorkerSelection = &marshal.WorkerSelection{SelectedModel: "sonnet-5.5"}
	workers := []boardmodel.Worker{
		{ID: "claude-1", Provider: "claude", TaskID: "T01", Heartbeat: true, Started: flowNow.Add(-14 * time.Minute), Beat: flowNow.Add(-8 * time.Second)},
		{ID: "claude-2", Provider: "claude", TaskID: "T02", Heartbeat: true, Started: flowNow.Add(-11 * time.Minute), Beat: flowNow.Add(-100 * time.Second)},
	}
	in := flowWith(run, nil, workers)
	in.selectedLane = "claude-2"
	in.limits, in.globalCap = map[string]int{"claude": 4, "agy": 4, "codex": 4}, 12
	got := flowLanes(in)
	if len(got.Items) != 2 {
		t.Fatalf("lanes = %+v", got.Items)
	}
	a, b := got.Items[0], got.Items[1]
	if a.Name != "claude-1" || a.Model != "sonnet-5.5" || a.Task != "T01 task T01" || a.Step != "working" || a.Elapsed != 14*time.Minute || a.LastSignal != 8*time.Second || a.Stale || a.Selected {
		t.Fatalf("lane 1 = %+v", a)
	}
	if b.LastSignal != 100*time.Second || !b.Stale || !b.Selected {
		t.Fatalf("lane 2 = %+v, want stale and selected", b)
	}
	if got.Limits != "limit claude 4 · total 12" {
		t.Fatalf("limits = %q", got.Limits)
	}
	if got.Max != 4 { // both lanes are Claude's, and Claude takes four
		t.Fatalf("most workers at once = %d", got.Max)
	}
	if s := limitsText(map[string]int{"claude": 2, "agy": 4}, 12, nil); s != "limit agy 4 · claude 2 · total 12" {
		t.Fatalf("limits without lanes = %q", s)
	}
}

// Task rows: files in one cell, writer and reviewer by provider, what a
// queued task waits on.
func TestFlowTasks(t *testing.T) {
	run := flowRun(marshal.Dispatching, 3, 1, 1)
	run.Tasks[2].DependsOn = []string{"T01", "T02"}
	evs := []events.Event{{Sequence: 1, RunID: "R-1", TaskID: "T01", Type: events.EventTypeMarshalTaskAccepted, At: flowNow, Data: map[string]any{"cross_review_provider": "antigravity"}}}
	// T02 has a live worker: without one and without a driver the row would
	// say "interrupted" instead of building.
	workers := []boardmodel.Worker{{ID: "claude-1", Provider: "claude", TaskID: "T02", Heartbeat: true, Started: flowNow.Add(-time.Minute), Beat: flowNow}}
	got := flowTasks(flowWith(run, evs, workers))
	if len(got) != 3 {
		t.Fatalf("tasks = %+v", got)
	}
	want := []vm.Task{
		{ID: "T01", Title: "task T01", Files: "review.go +1", Writer: "claude", Reviewer: "agy", State: "merged"},
		{ID: "T02", Title: "task T02", Files: "review.go +1", Writer: "claude", State: "building"},
		{ID: "T03", Title: "task T03", Files: "review.go +1", Writer: "claude", State: "waiting", Note: "waits T02"},
	}
	if w := got[2].Waiting; w == nil || w.Code != vm.WaitDependency || w.BlockerID != "T02" {
		t.Fatalf("T03 waits %+v, want its dependency T02", w)
	}
	for i := range want {
		if got[i].Waiting = nil; !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("task %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// The broker's tool calls become steps: a new lease starts a session, a
// repeat folds, receipts move only the quiet clock, prompt text never
// shows.
func TestStepsFromBrokerCalls(t *testing.T) {
	var s marshalSteps
	note := func(lease, provider, method string, raw json.RawMessage, at time.Time) {
		kind, text := stepOf(method, raw, nil)
		s.record(lease, provider, kind, text, at)
	}
	t0 := flowNow.Add(-10 * time.Minute)
	note("L1", "claude-code", "project_contract_context", json.RawMessage(`{}`), t0)
	note("L1", "claude-code", "project_contract_context", json.RawMessage(`{"read_id":"r","page":2}`), t0.Add(time.Minute))
	note("L1", "claude-code", "project_contract_submit", json.RawMessage(`{"submission_id":"s","proposal":{"secret":"prompt text"}}`), t0.Add(2*time.Minute))
	note("L1", "claude-code", "submit", json.RawMessage(`{"submission_id":"s2","proposal":{"action":"reassign","task_id":"T03","reason":"do not show this"}}`), t0.Add(3*time.Minute))
	note("L1", "claude-code", "receipt", json.RawMessage(`{"submission_id":"s2"}`), t0.Add(4*time.Minute))
	items, last, provider := s.snapshot()
	got := stepsView(items, last, marshalModelLabel(provider, "opus-5.5"), flowNow)
	var lines []string
	for _, st := range got.Items {
		lines = append(lines, st.Kind+" "+st.Text)
	}
	want := []string{"assign move a task to another worker T03", "submit architecture", "read architecture context ×2", "start session on claude"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("steps\n got %q\nwant %q", lines, want)
	}
	if got.Quiet != 6*time.Minute || got.Model != "claude opus-5.5" {
		t.Fatalf("quiet %s model %q", got.Quiet, got.Model)
	}
	for _, l := range lines {
		if strings.Contains(l, "prompt") || strings.Contains(l, "do not show") {
			t.Fatalf("step %q carries submitted text", l)
		}
	}
	note("L2", "codex", "memory_receipt", nil, flowNow)
	items, _, _ = s.snapshot()
	if items[0].Kind != "start" || items[0].Text != "session on codex" {
		t.Fatalf("new lease: %+v", items[0])
	}
	if v := stepsView(nil, time.Time{}, "", flowNow); v.Quiet != 0 || v.Items != nil {
		t.Fatalf("no calls: %+v", v)
	}
}

// The whole collector on a governed worker's run: the top bar, NOW row,
// the lane from its heartbeat and the task row agree.
func TestCollectV2FlowOnGovernedRun(t *testing.T) {
	beat := time.Now().Add(-90 * time.Second)
	w, _, _ := governedWorkspace(t, marshal.Dispatched, func() []app.WorkerBeat {
		return []app.WorkerBeat{{RunID: "R-80", TaskID: "browser-fixes", Worker: "codex", Started: time.Now().Add(-5 * time.Minute), Beat: beat}}
	})
	b := w.boardV2()
	if b.Top.Run != "R-80" || b.Top.State != "RUNNING" || b.Top.Workers != 1 || b.Top.Clock.IsZero() {
		t.Fatalf("top = %+v", b.Top)
	}
	if !strings.HasPrefix(b.NowLine.Marshal, "codex") || b.NowLine.Work != "1 building · 0 reviewing" || b.NowLine.FromYou == "" || !b.NowLine.FromYouOK {
		t.Fatalf("now = %+v", b.NowLine)
	}
	if len(b.Lanes.Items) != 1 || b.Lanes.Items[0].Name != "codex-1" || !b.Lanes.Items[0].Stale {
		t.Fatalf("lanes = %+v, want codex-1 stale after 90s", b.Lanes.Items)
	}
	if len(b.Tasks) != 1 || b.Tasks[0].ID != "browser-fixes" || b.Tasks[0].State != "building" || b.Tasks[0].Files != "app.js" {
		t.Fatalf("tasks = %+v", b.Tasks)
	}
	if b.Plan.Total != 1 || stageStates(b.Plan.Stages) != "+goal +reqs +design +arch +tasks *build(0/1) .review .merge" {
		t.Fatalf("plan = %+v", b.Plan)
	}
}

// The NOW line names the Marshal as the top bar does: "claude Opus 5.5 · ...",
// never the placeholder "Marshal".
func TestCollectV2FlowNowNamesMarshal(t *testing.T) {
	w := emptyBoardWorkspace(t)
	openQuietChat(w, "claude", "--model", "claude-opus-5-5", "--permission-mode", "dontAsk")
	b := w.boardV2()
	if b.Marshal.Provider != "claude" || b.Marshal.Model != "Opus 5.5" {
		t.Fatalf("top bar Marshal = %+v", b.Marshal)
	}
	if !strings.HasPrefix(b.NowLine.Marshal, "claude Opus 5.5") {
		t.Fatalf("NOW Marshal = %q, want it to start with %q", b.NowLine.Marshal, "claude Opus 5.5")
	}
	if strings.Contains(b.NowLine.Marshal, "Marshal") {
		t.Fatalf("NOW still names the provider %q", b.NowLine.Marshal)
	}
}

func TestConsoleCollectedPauses(t *testing.T) {
	for _, tc := range []struct {
		kind, code string
		recovering bool
		want       vm.RunState
	}{
		{marshal.SafetyStoppedKind, "", false, vm.RunPaused},
		{marshal.SafetyDecisionKind, marshal.CodeSafetyProviderLimit, true, vm.RunLimitPaused},
		{marshal.SafetyDecisionKind, marshal.CodeSafetyProviderLimit, false, vm.RunLimitPaused},
		{marshal.SafetyDecisionKind, marshal.CodeWallTime, false, vm.RunPaused},
		{pauseOther, "", false, vm.RunPaused},
		{pauseAuth, "", false, vm.RunPaused},
		{pauseQuota, "", false, vm.RunLimitPaused},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			run := flowRun(marshal.AwaitingUser, 1, 0, 0)
			run.Pause = &marshal.Pause{Kind: tc.kind, Code: tc.code, Action: marshal.PauseResume, ResumeState: marshal.Dispatching, Reason: "waiting"}
			if tc.code == marshal.CodeSafetyProviderLimit {
				run.Pause.TaskID = "T01"
				run.Pause.Until = flowNow.Add(time.Minute)
				if !tc.recovering {
					run.Tasks[0].LimitRecoveries = 1
					if app.LimitPauseRecoverable(run, 1) {
						t.Fatal("exhausted retry still recoverable")
					}
				}
			}
			in := flowWith(run, nil, nil)
			in.v.runtimeOwns = tc.recovering
			_, visible := in.v.stopNotice()
			if visible == (tc.recovering || tc.kind == marshal.SafetyStoppedKind) {
				t.Fatal("unexpected stop card visibility")
			}
			for independent := range 2 {
				if independent != 0 {
					in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})}
				}
				b := vm.Board{Top: flowTop(in), Inbox: flowInbox(in), Screen: vm.ScreenRunning}
				if visible {
					b.Paused = &vm.Paused{Kind: tc.kind, Title: "pause"}
				}
				legacyCount := b.Inbox.Count
				applyFromYou(in, &b)
				c := vm.ProjectConsole(b)
				if c.Run != tc.want || b.Inbox.Count != legacyCount || (b.Paused != nil) != visible {
					t.Fatalf("projection %+v, card %v, inbox %+v", c, b.Paused, b.Inbox)
				}
				if !visible {
					if independent == 0 && c.Attention != nil {
						t.Fatalf("invented action: %+v", c.Attention)
					}
					continue
				}
				if a := c.Attention; a == nil || a.Kind != vm.AttentionPause || a.Remaining == nil || *a.Remaining != independent {
					t.Fatalf("independent %d: %+v, inbox %+v", independent, a, b.Inbox)
				}
			}
		})
	}
}

func TestConsoleCollectedDecisions(t *testing.T) {
	check := func(in flowIn, kind string, want *int) {
		t.Helper()
		b := vm.Board{Top: flowTop(in), Inbox: flowInbox(in), Decision: &vm.Decision{Kind: kind, Title: "choose"}}
		applyFromYou(in, &b)
		if a := vm.ProjectConsole(b).Attention; a == nil || a.Kind != vm.AttentionDecision || !reflect.DeepEqual(a.Remaining, want) {
			t.Fatalf("%s: %+v, inbox %+v, facts %+v", kind, a, b.Inbox, b.Home)
		}
	}
	in := flowWith(flowRun(marshal.Drafting, 1, 0, 0), nil, nil)
	in.v.gates = []ownerGate{{kind: decisionPlan, title: "plan"}}
	in.v.board.Inbox = []boardmodel.InboxItem{planApproveRequest("R-1", "PLAN-1", 1)}
	check(in, decisionPlan, nil)
	in.v.board.Inbox[0].Request.OwnerConfirmation = true
	check(in, decisionPlan, new(1))
	in.v.gates = nil
	check(in, decisionProviderHomes, new(1))
	in.v.ask = &askCard{RequestReceipt: &askRequestReceipt{DeliveryState: app.OwnerAnswerQueued}}
	check(in, decisionInbox, new(0))
}

func TestConsoleCollectedManualAndChat(t *testing.T) {
	in := flowWith(flowRun(marshal.Dispatching, 1, 0, 0), nil, nil)
	in.manual = true
	in.chatPrompt = "provider dialog"
	for _, tc := range []struct {
		step string
		kind vm.AttentionKind
		left int
	}{
		{"build", vm.AttentionOwner, 1},
		{"merge", vm.AttentionInbox, 1},
		{"", vm.AttentionChat, 0},
	} {
		in.manualTurn = nil
		if tc.step != "" {
			in.manualTurn = &manualTurn{step: tc.step, task: "T01"}
		}
		b := vm.Board{Top: flowTop(in), Inbox: flowInbox(in), NowLine: flowNowLine(in)}
		applyFromYou(in, &b)
		if a := vm.ProjectConsole(b).Attention; a == nil || a.Kind != tc.kind || a.Remaining == nil || *a.Remaining != tc.left {
			t.Fatalf("%s: %+v, line %q, inbox %+v", tc.step, a, b.NowLine.FromYou, b.Inbox)
		}
	}
}

func TestConsoleDismissedSavedAnswer(t *testing.T) {
	for _, state := range []string{app.OwnerAnswerQueued} {
		t.Run(state, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			ask := &askCard{Question: "Continue?", RequestReceipt: &askRequestReceipt{DeliveryState: state}}
			w.ask.mu.Lock()
			w.ask.card = ask
			w.ask.mu.Unlock()
			w.dismissV2Card(ask.decisionKey())
			in := flowWith(flowRun(marshal.Dispatching, 1, 0, 1), nil, nil)
			in.v.ask = ask
			for independent := range 2 {
				if independent != 0 {
					in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})}
				}
				b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in), Screen: vm.ScreenRunning}
				w.collectV2CardsFrom(&b, in)
				c := vm.ProjectConsole(b)
				if b.Top.State != "YOUR TURN" || b.Inbox.Count != 1+independent || !b.Home.AnswerPending {
					t.Fatalf("legacy state %q, inbox %+v, facts %+v", b.Top.State, b.Inbox, b.Home)
				}
				if independent == 0 {
					if b.Decision != nil || c.Attention != nil || c.Run != vm.RunWorking {
						t.Fatalf("dismissed answer: %+v, decision %+v", c, b.Decision)
					}
				} else if a := c.Attention; a == nil || a.Kind != vm.AttentionDecision || a.Remaining == nil || *a.Remaining != 0 || c.Run != vm.RunNeedsYou {
					t.Fatalf("independent request: %+v, attention %+v", c, a)
				}
			}
		})
	}
}

func TestConsoleWebPauseInspection(t *testing.T) {
	t.Run("memory", testConsolePauseMemory)
	t.Run("approved amendment", testConsoleAmendmentResume)
	for _, tc := range []struct {
		code string
		want vm.RunState
	}{
		{marshal.CodeProviderQuota, vm.RunLimitPaused},
		{marshal.CodeSafetyProviderLimit, vm.RunLimitPaused},
		{marshal.CodeWorkerAuth, vm.RunPaused},
	} {
		t.Run(tc.code, func(t *testing.T) {
			w := consoleSnapshotWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			run := flowRun(marshal.AwaitingUser, 1, 0, 0)
			run.Pause = &marshal.Pause{Code: tc.code, Reason: "waiting", Action: marshal.PauseResume, ResumeState: marshal.Dispatching}
			if tc.code == marshal.CodeSafetyProviderLimit {
				run.Pause.Kind, run.Pause.TaskID = marshal.SafetyDecisionKind, "T01"
				run.Pause.Until = flowNow.Add(time.Minute)
				run.Tasks[0].LimitRecoveries = 1
			}
			w.setMarshalPanel(newMarshalPanel("R-1", "claude", run, "waiting"))
			r := permission.Request{Kind: "read", Object: "file", RunID: "R-1"}
			w.permissions.mu.Lock()
			w.permissions.inbox = []permission.Request{r}
			w.permissions.mu.Unlock()
			for _, key := range []string{"", permissionCardKey(r), ""} {
				w.setWebInboxDecision(key)
				b := w.webBoardFrame()
				c := vm.ProjectConsole(b)
				inspecting := key != ""
				if b.Inbox.Inspecting != inspecting || (b.Paused == nil) != inspecting || c.Run != tc.want || b.Home.RuntimeLimit {
					t.Fatalf("inspection %t: run %s, pause %+v, inbox %+v, facts %+v", inspecting, c.Run, b.Paused, b.Inbox, b.Home)
				}
				want := &vm.Attention{Kind: vm.AttentionPause, Remaining: new(1)}
				if inspecting {
					want = &vm.Attention{Kind: vm.AttentionDecision}
				}
				checkConsoleObligations(t, b, tc.want, want)
			}
		})
	}
}

func TestConsoleWebSentPlanInspection(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	w.v2m.probe = v2Probe{Lead: "claude", Installed: map[string]bool{"claude": true}}
	w.v2m.at = time.Now()
	w.v2m.key = "\x00"
	w.endOpening()
	// A plan check fix has an approval gate in both editions.
	run := flowRun(marshal.Drafting, 1, 0, 0)
	run.Pause = &marshal.Pause{Code: marshal.CodePlanCheckFix, Reason: "review the fix"}
	run.PendingAmendment = &marshal.PausedPlanDraft{}
	p := newMarshalPanel("R-1", "claude", run, "review")
	w.setMarshalPanel(p)
	gates := w.ownerGates(p)
	at := slices.IndexFunc(gates, func(g ownerGate) bool { return g.kind == decisionPlan })
	if at < 0 {
		t.Fatal("missing plan gate")
	}
	w.gates.mu.Lock()
	w.gates.sent = map[string]time.Time{gates[at].key: time.Now()}
	w.gates.mu.Unlock()
	r := permission.Request{Kind: "read", Object: "file", RunID: "R-1"}
	w.permissions.mu.Lock()
	w.permissions.inbox = []permission.Request{r}
	w.permissions.mu.Unlock()
	for _, key := range []string{"", permissionCardKey(r), ""} {
		w.setWebInboxDecision(key)
		b := w.webBoardFrame()
		want := &vm.Attention{Kind: vm.AttentionInbox, Remaining: new(0)}
		kind := decisionPlan
		if key != "" {
			want = &vm.Attention{Kind: vm.AttentionDecision}
			kind = decisionInbox
		}
		if b.Inbox.Inspecting != (key != "") || b.Decision == nil || b.Decision.Kind != kind || !b.Home.SentGate {
			t.Fatalf("inspection %t: decision %+v, facts %+v", key != "", b.Decision, b.Home)
		}
		if a := vm.ProjectConsole(b).Attention; !reflect.DeepEqual(a, want) {
			t.Fatalf("inspection %t: got %+v, want %+v, inbox %+v", key != "", a, want, b.Inbox)
		}
	}
}

func TestConsoleOptionalMemory(t *testing.T) {
	t.Run("saved answers", func(t *testing.T) { checkConsoleGoalReceipts(t, false) })
	memory := boardmodel.NewInboxItem(permission.Request{Kind: "memory", Object: "MEM-1"})
	read := boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})
	for _, manual := range []bool{true, false} {
		for _, running := range []bool{false, true} {
			in := flowIn{now: flowNow}
			want := vm.RunReady
			if running {
				in = flowWith(flowRun(marshal.Dispatching, 1, 0, 1), nil, nil)
				want = vm.RunWorking
			}
			in.manual = manual
			for _, items := range [][]boardmodel.InboxItem{{memory}, {memory, read}, {read, memory}} {
				in.v.board.Inbox = items
				d := inboxDecision(items[0])
				b := vm.Board{Top: flowTop(in), Inbox: flowInbox(in), Decision: &d.card}
				applyFromYou(in, &b)
				if b.Inbox.Count != len(items) || len(b.Inbox.Lines) != len(items) || b.Decision == nil {
					t.Fatalf("legacy inbox %+v, decision %+v", b.Inbox, b.Decision)
				}
				c := vm.ProjectConsole(b)
				left, kind := len(items)-1, vm.AttentionDecision
				if manual && marshal.ManualSafeguardsOptional {
					if len(items) == 1 {
						if c.Attention != nil || c.Run != want {
							t.Fatalf("optional offer: %+v, want %s", c, want)
						}
						b.Decision = nil
						applyFromYou(in, &b)
						if got := vm.ProjectConsole(b); got.Attention != nil || got.Run != want {
							t.Fatalf("dismissed offer: %+v", got)
						}
						continue
					}
					left = 0
					if items[0].Kind == boardmodel.InboxMemory {
						kind = vm.AttentionInbox
					}
				}
				if a := c.Attention; c.Run != vm.RunNeedsYou || a == nil || a.Kind != kind || a.Remaining == nil || *a.Remaining != left {
					t.Fatalf("manual %t, running %t: %+v, attention %+v, want %s with %d remaining", manual, running, c, a, kind, left)
				}
			}
		}
	}
	t.Run("goal before first run", func(t *testing.T) {
		w := emptyBoardWorkspace(t)
		defer w.Close()
		w.manualModeSeen.Store(true)
		in := flowIn{now: flowNow, goalGiven: true, goalText: "build a report"}
		in.v.board.Inbox = []boardmodel.InboxItem{memory}
		w.applyManualFlow(&in)
		if in.hasRun || in.milestone == nil || !in.milestone.OwnerTurn || in.milestone.Now != manualNextStep {
			t.Fatalf("missing Manual goal milestone: %+v", in.milestone)
		}
		for _, shown := range []bool{true, false} {
			b := vm.Board{Top: flowTop(in), NowLine: flowNowLine(in), Inbox: flowInbox(in)}
			if shown {
				d := inboxDecision(memory)
				b.Decision = &d.card
			}
			applyFromYou(in, &b)
			if b.Top.State != "YOUR TURN" || b.Inbox.Count != 1 || len(b.Inbox.Lines) != 1 || (b.Decision != nil) != shown {
				t.Fatalf("shown %t: legacy state %q, inbox %+v, decision %+v", shown, b.Top.State, b.Inbox, b.Decision)
			}
			kind := vm.AttentionOwner
			if !marshal.ManualSafeguardsOptional {
				kind = vm.AttentionInbox
				if shown {
					kind = vm.AttentionDecision
				}
			}
			c := vm.ProjectConsole(b)
			if c.Run != vm.RunNeedsYou || !reflect.DeepEqual(c.Attention, &vm.Attention{Kind: kind, Remaining: new(0)}) {
				t.Fatalf("shown %t: run %s, attention %+v, want %s", shown, c.Run, c.Attention, kind)
			}
		}
	})
	// A Manual command outside the inbox waits whether or not an offer is
	// shown beside it. The governed edition keeps memory a required decision.
	for _, step := range []string{"build", "close"} {
		in := flowWith(flowRun(marshal.Dispatching, 1, 0, 0), nil, nil)
		in.manual = true
		in.manualTurn = &manualTurn{step: step, task: "T01"}
		in.v.board.Inbox = []boardmodel.InboxItem{memory}
		d := inboxDecision(memory)
		b := vm.Board{Top: flowTop(in), NowLine: flowNowLine(in), Inbox: flowInbox(in), Decision: &d.card}
		applyFromYou(in, &b)
		if b.Top.State != "YOUR TURN" || b.Inbox.Count != 1 || b.Decision == nil || b.NowLine.FromYou != d.card.Title {
			t.Fatalf("%s: legacy state %q, inbox %+v, from you %q", step, b.Top.State, b.Inbox, b.NowLine.FromYou)
		}
		shown := vm.ProjectConsole(b)
		b.Decision = nil
		applyFromYou(in, &b)
		dismissed := vm.ProjectConsole(b)
		for _, tc := range []struct {
			name string
			c    vm.Console
			kind vm.AttentionKind
			left int
		}{
			{"shown", shown, vm.AttentionOwner, 0},
			{"dismissed", dismissed, vm.AttentionOwner, 0},
		} {
			if !marshal.ManualSafeguardsOptional {
				tc.left = 1
				if tc.name == "shown" {
					tc.kind = vm.AttentionDecision
				}
			}
			if a := tc.c.Attention; tc.c.Run != vm.RunNeedsYou || a == nil || a.Kind != tc.kind || a.Remaining == nil || *a.Remaining != tc.left {
				t.Fatalf("%s %s: %+v, attention %+v, want %s with %d remaining", step, tc.name, tc.c, a, tc.kind, tc.left)
			}
		}
	}
}

func TestConsoleClosedManualGoalTurn(t *testing.T) {
	for _, want := range []vm.RunState{vm.RunDoneChecked, vm.RunDoneUnchecked, vm.RunCancelled, vm.RunUndelivered} {
		t.Run(string(want), func(t *testing.T) {
			run := flowRun(marshal.Closed, 1, 1, 0)
			run.Settings.WorkMode = marshal.WorkModeManual
			switch want {
			case vm.RunDoneChecked:
				run.ManualVerificationCommit = "checked"
			case vm.RunCancelled:
				run.Tasks[0].State, run.Tasks[0].OwnerDropped = marshal.Cancelled, true
				fallthrough
			case vm.RunUndelivered:
				run.DeliveryKind = app.DeliveryNotDelivered
			}
			in := flowWith(run, nil, nil)
			in.manual, in.lastRun = true, closedManualFlowPanel(in.panel)
			for _, sent := range []bool{false, true, false} {
				in.ownerGoalSent = sent
				b := vm.Board{LastRun: in.lastRun, Top: flowTop(in), NowLine: flowNowLine(in), Plan: flowPlan(in), Inbox: flowInbox(in)}
				applyFromYou(in, &b)
				expected := want
				if sent {
					expected = vm.RunPlanning
				}
				if marshal.ManualSafeguardsOptional && (!b.LastRun || b.Top.State != "READY") {
					t.Fatalf("lost closed panel: last %t, state %s", b.LastRun, b.Top.State)
				}
				if got := vm.ProjectConsole(b).Run; got != expected {
					t.Fatalf("sent %t, got %s, want %s", sent, got, expected)
				}
			}
		})
	}
}

func planApproveRequest(runID, planID string, version int64) boardmodel.InboxItem {
	r := permission.Request{Kind: "marshal-command", Object: "/marshal approve", RunID: runID}
	if planID != "" {
		data, _ := json.Marshal(app.PlanApprovalSnapshot{PlanID: planID, PlanVersion: version})
		r.ApprovalBinding = string(data)
	}
	return boardmodel.NewInboxItem(r)
}

func TestConsolePlanApprovalMembership(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	partial := planApproveRequest("R-1", "PLAN-1", 1)
	binding := app.PlanApprovalSnapshot{PlanID: "PLAN-1", PlanVersion: 1, Revision: 3, Repository: "repo", TargetRef: "main", PackDigest: "pack"}
	request := func(snapshot app.PlanApprovalSnapshot) boardmodel.InboxItem {
		item := partial
		data, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		item.Request.ApprovalBinding = string(data)
		return item
	}
	revision, repository, target, pack := binding, binding, binding, binding
	revision.Revision++
	repository.Repository = "other"
	target.TargetRef = "release"
	pack.PackDigest = "changed"
	bound := request(binding)
	again := bound
	again.Request.Detail = "asked again"
	unbound := planApproveRequest("R-1", "", 0)
	garbled := unbound
	garbled.Request.ApprovalBinding = "{"
	read := boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})
	for _, tc := range []struct {
		name  string
		items []boardmodel.InboxItem
		left  *int
	}{
		{"plan fields only", []boardmodel.InboxItem{partial}, nil},
		{"no reviewed snapshot", []boardmodel.InboxItem{bound}, nil},
		{"different store revision", []boardmodel.InboxItem{request(revision)}, nil},
		{"different repository", []boardmodel.InboxItem{request(repository)}, nil},
		{"different target", []boardmodel.InboxItem{request(target)}, nil},
		{"different pack", []boardmodel.InboxItem{request(pack)}, nil},
		{"same plan and request", []boardmodel.InboxItem{read, bound}, nil},
		{"other run", []boardmodel.InboxItem{planApproveRequest("R-2", "PLAN-1", 1)}, new(1)},
		{"unbound run", []boardmodel.InboxItem{planApproveRequest("", "PLAN-1", 1)}, new(1)},
		{"other revision", []boardmodel.InboxItem{planApproveRequest("R-1", "PLAN-1", 2)}, new(1)},
		{"other plan", []boardmodel.InboxItem{planApproveRequest("R-1", "PLAN-2", 1)}, new(1)},
		{"other run and same plan", []boardmodel.InboxItem{planApproveRequest("R-2", "PLAN-1", 1), bound}, nil},
		{"missing binding", []boardmodel.InboxItem{unbound}, nil},
		{"unreadable binding", []boardmodel.InboxItem{garbled}, nil},
		{"missing binding beside same plan", []boardmodel.InboxItem{bound, unbound}, nil},
		{"two same plan requests", []boardmodel.InboxItem{bound, again}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := flowWith(flowRun(marshal.Drafting, 1, 0, 0), nil, nil)
			in.v.gates = []ownerGate{{kind: decisionPlan, key: "plan"}}
			in.v.board.Inbox = tc.items
			b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
			w.collectV2CardsFrom(&b, in)
			// Legacy: the gate and every request are listed and counted, and
			// the plan card stays the selected decision.
			if b.Decision == nil || b.Decision.Kind != decisionPlan || b.Inbox.Count != 1+len(tc.items) || len(b.Inbox.Lines) != b.Inbox.Count {
				t.Fatalf("decision %+v, inbox %+v", b.Decision, b.Inbox)
			}
			a := vm.ProjectConsole(b).Attention
			if a == nil || a.Kind != vm.AttentionDecision || !reflect.DeepEqual(a.Remaining, tc.left) {
				t.Fatalf("attention %+v, facts %+v, want %v remaining", a, b.Home, tc.left)
			}
		})
	}
}

func TestConsoleSentPlanGate(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	read := boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})
	approve := planApproveRequest("R-1", "PLAN-1", 1)
	for _, tc := range []struct {
		name  string
		items []boardmodel.InboxItem
		kind  vm.AttentionKind
		left  *int
	}{
		{"sent only", nil, "", nil},
		{"independent request", []boardmodel.InboxItem{read}, vm.AttentionInbox, new(0)},
		{"other run's approval", []boardmodel.InboxItem{planApproveRequest("R-2", "PLAN-1", 1)}, vm.AttentionInbox, new(0)},
		{"same plan", []boardmodel.InboxItem{approve}, vm.AttentionDecision, nil},
		{"same plan and request", []boardmodel.InboxItem{approve, read}, vm.AttentionDecision, nil},
		{"unbound approval", []boardmodel.InboxItem{planApproveRequest("R-1", "", 0)}, vm.AttentionDecision, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := flowWith(flowRun(marshal.Drafting, 1, 0, 0), nil, nil)
			in.v.gates = []ownerGate{{kind: decisionPlan, key: "plan", sent: true}}
			in.v.board.Inbox = tc.items
			b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
			w.collectV2CardsFrom(&b, in)
			if b.Decision == nil || b.Decision.Kind != decisionPlan || b.Inbox.Count != len(tc.items) {
				t.Fatalf("decision %+v, inbox %+v", b.Decision, b.Inbox)
			}
			c := vm.ProjectConsole(b)
			if tc.kind == "" {
				if c.Attention != nil || c.Run != vm.RunPlanning {
					t.Fatalf("sent gate is owner work: %+v, facts %+v", c, b.Home)
				}
				return
			}
			// A drafting run reads planning while the owner is asked.
			if a := c.Attention; c.Run != vm.RunPlanning || a == nil || a.Kind != tc.kind || !reflect.DeepEqual(a.Remaining, tc.left) {
				t.Fatalf("%+v, attention %+v, facts %+v, want %s with %v remaining", c, a, b.Home, tc.kind, tc.left)
			}
		})
	}
}

// After gateResend a sent reply may be sent again: the gate is owner work
// again. Only the governed build asks the owner to approve each plan.
func TestConsoleSentPlanGateResend(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	in := flowWith(flowRun(marshal.Drafting, 1, 0, 0), nil, nil)
	gates := w.ownerGates(in.panel)
	at := slices.IndexFunc(gates, func(g ownerGate) bool { return g.kind == decisionPlan })
	if (at >= 0) != ownerPlanGate {
		t.Fatalf("plan gate %v, ownerPlanGate %t", gates, ownerPlanGate)
	}
	if at < 0 {
		return
	}
	key := gates[at].key
	for _, items := range [][]boardmodel.InboxItem{nil, {planApproveRequest("R-1", "PLAN-1", 1)}} {
		for _, sentAt := range []time.Time{time.Now(), time.Now().Add(-gateResend - time.Second)} {
			w.gates.mu.Lock()
			w.gates.sent = map[string]time.Time{key: sentAt}
			w.gates.mu.Unlock()
			in.v.gates = w.ownerGates(in.panel)
			in.v.board.Inbox = items
			b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
			w.collectV2CardsFrom(&b, in)
			sent := in.v.gates[at].sent
			if sent != (time.Since(sentAt) < gateResend) || b.Decision == nil || b.Decision.Kind != decisionPlan {
				t.Fatalf("sent %t, decision %+v", sent, b.Decision)
			}
			c := vm.ProjectConsole(b)
			if sent && len(items) == 0 {
				if c.Attention != nil {
					t.Fatalf("sent gate is owner work: %+v", c.Attention)
				}
				continue
			}
			var left *int
			if len(items) == 0 {
				left = new(0)
			}
			if a := c.Attention; a == nil || a.Kind != vm.AttentionDecision || !reflect.DeepEqual(a.Remaining, left) {
				t.Fatalf("sent %t, %d requests: attention %+v, facts %+v", sent, len(items), a, b.Home)
			}
		}
	}
}

// A saved answer, shown or dismissed, sets nothing aside for the owner and
// keeps the run's own state while the dispatch goes on.
func TestConsoleSavedAnswerKeepsRunState(t *testing.T) {
	for _, state := range []string{app.OwnerAnswerQueued} {
		for _, dismissed := range []bool{false, true} {
			name := state + " shown"
			if dismissed {
				name = state + " dismissed"
			}
			t.Run(name, func(t *testing.T) {
				w := emptyBoardWorkspace(t)
				defer w.Close()
				defer v2Cards.Delete(w)
				// A recorded probe: readiness adds no row of its own.
				w.v2m.probe = v2Probe{Lead: "claude", Installed: map[string]bool{"claude": true}}
				w.v2m.at = time.Now()
				w.v2m.key = "\x00"
				w.endOpening()
				w.setMarshalPanel(newMarshalPanel("R-1", "claude", flowRun(marshal.Dispatching, 2, 0, 1), "working"))
				if b := w.webBoardFrame(); vm.ProjectConsole(b).Run != vm.RunWorking || vm.ProjectConsole(b).Attention != nil {
					t.Fatalf("before the answer: %+v, top %+v, inbox %+v, now %+v, facts %+v", vm.ProjectConsole(b).Attention, b.Top, b.Inbox, b.NowLine, b.Home)
				}
				ask := &askCard{Question: "Continue?", RequestReceipt: &askRequestReceipt{DeliveryState: state}}
				w.ask.mu.Lock()
				w.ask.card = ask
				w.ask.mu.Unlock()
				if dismissed {
					w.dismissV2Card(ask.decisionKey())
				}
				b := w.webBoardFrame()
				if b.Top.State != "YOUR TURN" || !b.Home.AnswerPending || (b.Decision == nil) != dismissed {
					t.Fatalf("legacy state %q, decision %+v, facts %+v", b.Top.State, b.Decision, b.Home)
				}
				if !dismissed && (b.Screen != vm.ScreenDecision || !b.Decision.AnswerPending) {
					t.Fatalf("saved answer card: screen %v, decision %+v", b.Screen, b.Decision)
				}
				if c := vm.ProjectConsole(b); c.Run != vm.RunWorking || c.Attention != nil {
					t.Fatalf("saved answer: %s %+v, top %+v, inbox %+v, now %+v, facts %+v", c.Run, c.Attention, b.Top, b.Inbox, b.NowLine, b.Home)
				}
			})
		}
	}
}

func checkConsoleObligations(t *testing.T, b vm.Board, run vm.RunState, want *vm.Attention) {
	t.Helper()
	c := vm.ProjectConsole(b)
	if c.Run != run || !reflect.DeepEqual(c.Attention, want) {
		t.Fatalf("got %s %+v, want %s %+v, facts %+v, inbox %+v", c.Run, c.Attention, run, want, b.Home, b.Inbox)
	}
	var wire *webboard.Attention
	if want != nil {
		wire = &webboard.Attention{Kind: string(want.Kind), Remaining: want.Remaining}
	}
	if f := webboard.FromBoard(b).Console; f == nil || f.Run != string(run) || !reflect.DeepEqual(f.Attention, wire) {
		t.Fatalf("Web console %+v, want %s %+v", f, run, wire)
	}
}

func TestConsoleManualPauseRecovery(t *testing.T) {
	for _, step := range []string{"build", "merge"} {
		t.Run(step, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			run := flowRun(marshal.AwaitingUser, 1, 0, 0)
			run.Settings.WorkMode = marshal.WorkModeManual
			run.Pause = &marshal.Pause{TaskID: "T01", Code: marshal.CodeGitIdentity, Action: marshal.PauseResume, Reason: "set Git identity"}
			if step == "merge" {
				run.Tasks[0].State = marshal.HandedIn
				run.Pause.Code, run.Pause.Reason = marshal.CodeReviewDisagreement, "review disagreement"
			}
			in := flowWith(run, nil, nil)
			in.manual = true
			if step == "merge" {
				in.v.manualMerges = map[string]app.ManualCheckedMerge{"T01": {Attempt: 1}}
			}
			in.manualTurn = w.manualTurnNow(in.panel.RunID, run, in.v)
			if turn := in.manualTurn; turn == nil || !turn.afterPause || turn.step != step {
				t.Fatalf("missing recovery: %+v", turn)
			}
			for independent := range 2 {
				if independent != 0 {
					in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})}
				}
				b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
				w.collectV2CardsFrom(&b, in)
				if b.Paused == nil || b.Decision != nil {
					t.Fatalf("lost selected pause: %+v, decision %+v", b.Paused, b.Decision)
				}
				checkConsoleObligations(t, b, vm.RunPaused, &vm.Attention{Kind: vm.AttentionPause, Remaining: new(independent)})
			}
		})
	}
}

func TestConsoleRecoveryCheckAdvice(t *testing.T) {
	// Omitted checks and skipped tests are said inside the merge row itself.
	// So is a check that could not run, unless the edition holds the merge for
	// it: then it has its own row.
	ownRow := 3
	if marshal.NotRunCheckBlocks {
		ownRow = 4
	}
	for _, tc := range []struct {
		name     string
		omitted  bool
		reason   string
		advisory bool
		rows     int
		inline   string
	}{
		{"check omitted", true, "", false, 3, "check not run: checks skipped (--skip-tests)"},
		{"command reported skipped tests", false, marshal.CheckSkippedReason, false, 3, ""},
		{"check could not start", false, "the check could not start", marshal.NotRunCheckBlocks, ownRow, "check not run: the check could not start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			run := flowRun(marshal.AwaitingUser, 2, 0, 0)
			run.Settings.WorkMode = marshal.WorkModeManual
			run.Pause = &marshal.Pause{TaskID: "T01", Code: marshal.CodeReviewDisagreement, Action: marshal.PauseResume, Reason: "review disagreement"}
			task := &run.Tasks[0]
			task.State = marshal.Accepted
			task.Checks = []marshal.Check{{Command: "check"}}
			task.HandInChecksOmitted = tc.omitted
			if !tc.omitted {
				task.ResultCommit, task.OwnerCheckCommit = "result", "result"
				task.OwnerCheckCommand = "check"
				task.OwnerCheckState, task.OwnerCheckLine = marshal.OwnerCheckNotRun, tc.reason
			}
			// The other task has its own missing check and still needs a decision.
			run.Tasks[1].State = marshal.Accepted
			in := flowWith(run, nil, nil)
			in.manual = true
			in.v.manualMerges = map[string]app.ManualCheckedMerge{"T01": {Attempt: 1}}
			in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"})}
			in.manualTurn = w.manualTurnNow(in.panel.RunID, run, in.v)
			b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
			w.collectV2CardsFrom(&b, in)
			if !b.Home.MergeResolvesPause || b.Home.MergeCheckAdvisory != tc.advisory ||
				b.Inbox.Count != tc.rows || len(b.Inbox.Lines) != tc.rows {
				t.Fatalf("recovery facts %+v, inbox %+v", b.Home, b.Inbox)
			}
			merge := slices.IndexFunc(b.Inbox.Lines, func(line string) bool { return strings.HasPrefix(line, "T01 ") })
			if merge < 0 || tc.inline != "" && !strings.Contains(b.Inbox.Lines[merge], tc.inline) {
				t.Fatalf("merge row lost its check advice %q: %q", tc.inline, b.Inbox.Lines)
			}
			checkConsoleObligations(t, b, vm.RunPaused, &vm.Attention{Kind: vm.AttentionPause, Remaining: new(2)})
		})
	}
}

func TestConsoleGuardAssociation(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	alert := &guardAlert{at: flowNow, paths: []string{"file"}}
	w.guard.alert = alert
	ask := &askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Keep or undo?",
		Choices: []askChoice{{Label: "Keep"}, {Label: "Undo"}}, guard: alert}
	w.ask.card = ask
	for _, tc := range []struct {
		name  string
		guard *guardAlert
		left  *int
	}{
		{"linked keep or undo", alert, nil},
		{"unrelated", nil, new(1)},
		{"previous alert", &guardAlert{at: flowNow}, new(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ask.guard = tc.guard
			in := w.flowInputs()
			b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
			w.collectV2CardsFrom(&b, in)
			if b.Inbox.Count != 2 || b.Decision == nil || b.Decision.Kind != decisionAsk {
				t.Fatalf("expected question and alert: %+v, %+v", b.Decision, b.Inbox)
			}
			checkConsoleObligations(t, b, vm.RunNeedsYou, &vm.Attention{Kind: vm.AttentionDecision, Remaining: tc.left})
		})
	}
}

func TestConsoleLateAnswerReceipt(t *testing.T) {
	t.Run("goal before first run", func(t *testing.T) { checkConsoleGoalReceipts(t, true) })
	for _, state := range []string{app.OwnerAnswerQueued} {
		t.Run(state, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			ask := askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Continue?"}
			saved := ask
			saved.RequestReceipt = &askRequestReceipt{DeliveryState: state}
			w.ask.card = &saved
			in := flowWith(flowRun(marshal.Dispatching, 1, 0, 1), nil, nil)
			in.v.ask = &ask
			collect := func() vm.Board {
				b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in), Screen: vm.ScreenDecision}
				w.collectV2CardsFrom(&b, in)
				if b.Top.State != "YOUR TURN" || len(b.Inbox.Lines) != 1+len(in.v.board.Inbox) {
					t.Fatalf("legacy state changed: %s %+v", b.Top.State, b.Inbox)
				}
				return b
			}
			b := collect()
			if b.Decision == nil || !b.Decision.AnswerPending {
				t.Fatal("missing selected receipt")
			}
			checkConsoleObligations(t, b, vm.RunWorking, nil)
			saved.Revision++
			checkConsoleObligations(t, collect(), vm.RunNeedsYou, &vm.Attention{Kind: vm.AttentionInbox})
			saved.Revision--
			r := permission.Request{Kind: "read", Object: "file"}
			in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(r)}
			checkConsoleObligations(t, collect(), vm.RunNeedsYou, &vm.Attention{Kind: vm.AttentionDecision, Remaining: new(0)})
			w.dismissV2Card(permissionCardKey(r))
			checkConsoleObligations(t, collect(), vm.RunNeedsYou, &vm.Attention{Kind: vm.AttentionInbox, Remaining: new(0)})
		})
	}
}

func testConsoleAmendmentResume(t *testing.T) {
	w := consoleSnapshotWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	run := flowRun(marshal.Drafting, 1, 0, 0)
	run.Pause = &marshal.Pause{Code: marshal.CodePlanCheckFix, Reason: "review the fix"}
	run.PendingAmendment = &marshal.PausedPlanDraft{}
	run.AmendmentPendingResume = true
	p := newMarshalPanel("R-1", "claude", run, "approved")
	p.amendedPlan.PlanID, p.amendedPlan.PlanVersion = run.PlanID, 2
	w.setMarshalPanel(p)
	r := permission.Request{Kind: "read", Object: "file", RunID: "R-1"}
	w.permissions.mu.Lock()
	w.permissions.inbox = []permission.Request{r}
	w.permissions.mu.Unlock()
	for _, key := range []string{"", permissionCardKey(r), ""} {
		w.setWebInboxDecision(key)
		b := w.webBoardFrame()
		if b.Top.State != "PLANNING" || !b.Home.AmendmentResume || !b.Home.OwnerPause ||
			b.Inbox.Inspecting != (key != "") || (b.Paused == nil) != (key != "") || p.run.State != marshal.Drafting {
			t.Fatalf("unexpected amendment snapshot: %s %+v %+v", b.Top.State, b.Home, b.Paused)
		}
		want := &vm.Attention{Kind: vm.AttentionPause, Remaining: new(1)}
		if key != "" {
			want = &vm.Attention{Kind: vm.AttentionDecision}
		}
		checkConsoleObligations(t, b, vm.RunPaused, want)
	}
}

func testConsolePauseMemory(t *testing.T) {
	for _, kind := range []string{pauseOther, marshal.SafetyStoppedKind} {
		t.Run(kind, func(t *testing.T) {
			w := consoleSnapshotWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			w.manualModeSeen.Store(true)
			run := flowRun(marshal.AwaitingUser, 1, 0, 0)
			run.Settings.WorkMode = marshal.WorkModeManual
			run.Pause = &marshal.Pause{Kind: kind, Action: marshal.PauseResume, ResumeState: marshal.Dispatching, Reason: "waiting"}
			w.setMarshalPanel(newMarshalPanel("R-1", "claude", run, "waiting"))
			r := permission.Request{Kind: "memory", Object: "MEM-1", RunID: "R-1"}
			w.permissions.mu.Lock()
			w.permissions.inbox = []permission.Request{r}
			w.permissions.mu.Unlock()
			for _, key := range []string{"", permissionCardKey(r), ""} {
				w.setWebInboxDecision(key)
				b := w.webBoardFrame()
				owner := kind != marshal.SafetyStoppedKind
				if b.Home.OwnerPause != owner || b.Inbox.Inspecting != (key != "") ||
					(b.Paused != nil) != (owner && key == "") {
					t.Fatalf("pause %+v, facts %+v, inbox %+v", b.Paused, b.Home, b.Inbox)
				}
				var want *vm.Attention
				switch {
				case !marshal.ManualSafeguardsOptional && (key != "" || !owner):
					want = &vm.Attention{Kind: vm.AttentionDecision}
					if key == "" {
						want.Remaining = new(0)
					}
				case owner:
					want = &vm.Attention{Kind: vm.AttentionPause}
					if key == "" {
						want.Remaining = new(0)
						if !marshal.ManualSafeguardsOptional {
							want.Remaining = new(1)
						}
					}
				}
				checkConsoleObligations(t, b, vm.RunPaused, want)
			}
		})
	}
	// Inject the runtime verdict at the collector boundary. A live Manual
	// run cannot opt into automatic recovery.
	w := consoleSnapshotWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	run := flowRun(marshal.AwaitingUser, 1, 0, 0)
	run.Pause = &marshal.Pause{Kind: marshal.SafetyDecisionKind, Code: marshal.CodeSafetyProviderLimit}
	in := flowWith(run, nil, nil)
	in.manual, in.v.runtimeOwns = true, true
	in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "memory", Object: "MEM-1"})}
	b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
	w.collectV2CardsFrom(&b, in)
	if b.Home.OwnerPause || b.Paused != nil || b.Decision == nil || !b.Decision.MemoryRequest {
		t.Fatalf("unexpected recovery snapshot: %+v %+v", b.Home, b.Decision)
	}
	b.Inbox.Inspecting = true
	var want *vm.Attention
	if !marshal.ManualSafeguardsOptional {
		want = &vm.Attention{Kind: vm.AttentionDecision}
	}
	checkConsoleObligations(t, b, vm.RunLimitPaused, want)
}

func checkConsoleGoalReceipts(t *testing.T, late bool) {
	for _, state := range []string{app.OwnerAnswerQueued} {
		t.Run(state, func(t *testing.T) {
			w := consoleSnapshotWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			w.manualModeSeen.Store(true)
			ask := askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Continue?"}
			saved := ask
			saved.RequestReceipt = &askRequestReceipt{DeliveryState: state}
			w.ask.card = &saved
			in := flowIn{now: flowNow, goalGiven: true, goalText: "build a report"}
			in.v.ask = &saved
			if late {
				in.v.ask = &ask
			}
			w.applyManualFlow(&in)
			if in.milestone == nil || !in.milestone.OwnerTurn || in.milestone.Now != manualNextStep {
				t.Fatal("missing Manual milestone")
			}
			r := permission.Request{Kind: "memory", Object: "MEM-1"}
			for _, offer := range []string{"absent", "shown", "dismissed"} {
				if offer == "shown" {
					in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(r)}
				}
				if offer == "dismissed" {
					w.dismissV2Card(permissionCardKey(r))
				}
				b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
				w.collectV2CardsFrom(&b, in)
				if b.Home.AnswerInLines != late || b.Inbox.Count != 1+len(in.v.board.Inbox) ||
					offer == "shown" && (b.Decision == nil || !b.Decision.MemoryRequest) ||
					offer == "dismissed" && (b.Decision == nil || !b.Decision.AnswerPending) {
					t.Fatalf("%s: facts %+v, decision %+v, inbox %+v", offer, b.Home, b.Decision, b.Inbox)
				}
				kind := vm.AttentionOwner
				if !marshal.ManualSafeguardsOptional && offer != "absent" {
					kind = vm.AttentionInbox
					if offer == "shown" {
						kind = vm.AttentionDecision
					}
				}
				checkConsoleObligations(t, b, vm.RunNeedsYou, &vm.Attention{Kind: kind, Remaining: new(0)})
			}
		})
	}
}

func TestConsoleIndependentDecisions(t *testing.T) {
	for _, outside := range []string{decisionProviderHomes, decisionCrash, decisionOldWorkers} {
		t.Run(outside, func(t *testing.T) {
			w := consoleSnapshotWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			in := flowIn{now: flowNow}
			var primary, primaryKey, otherKey string
			if outside == decisionProviderHomes {
				w.remoteProviderHomes.Revision = "restart"
				in.v.ask = &askCard{ID: "question", Launch: "launch", Revision: 1, Question: "Continue?"}
				w.ask.card = in.v.ask
				primary, primaryKey, otherKey = decisionAsk, in.v.ask.decisionKey(), "restart"
			} else {
				otherKey = crashDecision("failure").key
				if outside == decisionCrash {
					w.crashAsk.records = []bugreport.FailureRecord{{ID: "failure"}}
				} else {
					old := []app.OldWorkerRecords{{RunID: "closed", Workers: 1, Bytes: 10, Revision: "shown"}}
					w.setOldWorkers(old)
					otherKey = oldWorkersKey(old)
				}
				r := permission.Request{Kind: "read", Object: "file"}
				in.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(r)}
				primary, primaryKey = decisionInbox, permissionCardKey(r)
			}
			check := func(card string, kind vm.AttentionKind, left int) {
				t.Helper()
				b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
				w.collectV2CardsFrom(&b, in)
				if card == "" && b.Decision != nil || card != "" && (b.Decision == nil || b.Decision.Kind != card) {
					t.Fatalf("want card %q, got %+v", card, b.Decision)
				}
				checkConsoleObligations(t, b, vm.RunNeedsYou, &vm.Attention{Kind: kind, Remaining: &left})
			}
			check(primary, vm.AttentionDecision, 1)
			w.dismissV2Card(primaryKey)
			check(outside, vm.AttentionDecision, 1)
			w.dismissV2Card(otherKey)
			check("", vm.AttentionInbox, 1)
			in.v.ask, w.ask.card, in.v.board.Inbox = nil, nil, nil
			check("", vm.AttentionOwner, 0)
			w.remoteProviderHomes.Kept = true
			w.crashAsk.records = nil
			w.setOldWorkers(nil)
			b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
			w.collectV2CardsFrom(&b, in)
			checkConsoleObligations(t, b, vm.RunReady, nil)
		})
	}
}
