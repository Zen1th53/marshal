package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Every order whose build was cut off says so on its row, the run counts them,
// and the Web Board has the same line. A build that still runs is counted apart.
func TestSeveralOrdersCutOff(t *testing.T) {
	for name, tc := range map[string]struct {
		states []marshal.TaskState
		cut    []string
		work   string
	}{
		"two at once":           {[]marshal.TaskState{marshal.Queued, marshal.Queued}, []string{"order-1", "order-2"}, "2 interrupted"},
		"one while one builds":  {[]marshal.TaskState{marshal.Queued, marshal.Dispatched}, []string{"order-1"}, "1 building · 0 reviewing · 1 interrupted"},
		"one beside a new one":  {[]marshal.TaskState{marshal.Queued, marshal.Queued}, []string{"order-2"}, "1 interrupted · 1 queued"},
		"all three at one time": {[]marshal.TaskState{marshal.Queued, marshal.Dispatched, marshal.Queued}, []string{"order-1"}, "1 building · 0 reviewing · 1 interrupted · 1 queued"},
	} {
		t.Run(name, func(t *testing.T) {
			w := &Workspace{}
			now := time.Now()
			run := marshal.Run{State: marshal.Dispatching, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual, ReworkLimit: 2}}
			var attempts []marshal.ManualAttempt
			for i, state := range tc.states {
				id := "order-" + string(rune('1'+i))
				run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: id, Title: "task " + id, Worker: "codex", State: state})
				if slices.Contains(tc.cut, id) {
					attempts = append(attempts, marshal.ManualAttempt{RequestID: id, RunID: "R-1", TaskID: id, Stage: "build", Started: now, Finished: now, Outcome: marshal.ManualInterrupted})
				}
			}
			b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: now}, nil)
			for _, task := range run.Tasks {
				if task.State == marshal.Dispatched {
					b.Lanes = []boardmodel.Lane{{TaskID: task.PlanTaskID, State: boardmodel.LaneWorking}}
				}
			}
			p := &MarshalPanel{RunID: "R-1", Provider: "codex", State: run.State, Board: b, run: run}
			in := flowIn{now: now, hasRun: true, panel: p, run: run, v: boardVisual{board: b, now: now, cutOffs: map[string]vm.CutOff{}}}
			for _, task := range run.Tasks {
				if c := vm.CutOffBuild(task, attempts, "/p"); c != nil {
					in.v.cutOffs[task.PlanTaskID] = *c
				}
			}
			w.applyManualFlow(&in)

			if got := flowRunWork(in); got != tc.work {
				t.Errorf("the run says %q, want %q", got, tc.work)
			}
			rows := flowTasks(in)
			for _, row := range rows {
				cut := slices.Contains(tc.cut, row.ID)
				if (row.Note == vm.CutOffNote) != cut {
					t.Errorf("%s: note %q, cut off %v", row.ID, row.Note, cut)
				}
				if cut && (row.Waiting == nil || !strings.Contains(row.Waiting.Label, "interrupted")) {
					t.Errorf("%s waits for %+v", row.ID, row.Waiting)
				}
			}
			frame := webboard.FromBoard(vm.Board{Now: now, Top: flowTop(in), NowLine: flowNowLine(in), Tasks: rows})
			if frame.NowLine.Work != tc.work {
				t.Errorf("the Web says %q, want %q", frame.NowLine.Work, tc.work)
			}
		})
	}
}

// An order that was cut off in an earlier run that is still open reads as
// interrupted too, beside the run of now.
func TestOrderCutOffInAnEarlierOpenRun(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "earlier-cut-off")
	enableManualPlanningForTest(t, w)
	st, project := rt.Store(), rt.ProjectID()
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	for _, id := range []string{"RUN-1", "RUN-2"} {
		run := marshal.Run{PlanID: "plan-" + id, PlanVersion: 1, Settings: settings, State: marshal.Approved,
			Tasks: []marshal.Task{{PlanTaskID: "order-1", Title: "task of " + id, Worker: "codex", State: marshal.Queued}}}
		if _, err := st.SetMarshalRun(t.Context(), project, id, run, 0); err != nil {
			t.Fatal(err)
		}
		if id == "RUN-2" {
			w.setMarshalPanel(newMarshalPanel(id, "codex", run, ""))
		}
	}
	at := time.Now().Add(-time.Minute)
	attempt := marshal.ManualAttempt{RequestID: "cut", RunID: "RUN-1", TaskID: "order-1", Stage: "build", Phase: "building", Started: at, Deadline: at.Add(time.Hour)}
	if err := st.StartManualAttempt(t.Context(), project, attempt); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishManualAttempt(t.Context(), project, "cut", marshal.ManualInterrupted, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	w.readManualRunHistory(t.Context(), project)

	in := w.flowInputs()
	var b vm.Board
	w.collectV2Flow(&b, in)
	rows := b.Tasks
	for _, earlier := range b.EarlierRuns {
		rows = append(rows, earlier.Tasks...)
	}
	cut := 0
	for _, row := range rows {
		if row.Note != vm.CutOffNote {
			continue
		}
		cut++
		if !strings.Contains(row.Title, "task of RUN-1") || row.Waiting == nil || !strings.Contains(row.Waiting.Label, "interrupted") {
			t.Errorf("row %+v, waits %+v", row, row.Waiting)
		}
	}
	if len(rows) != 2 || cut != 1 {
		t.Fatalf("%d rows say interrupted: %+v", cut, rows)
	}
	if strings.Contains(b.NowLine.Work, "interrupted") {
		t.Errorf("the run of now says %q", b.NowLine.Work)
	}
}
