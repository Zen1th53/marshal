package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestBoardStartupShowsLastFinishedRun(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "board.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(ctx, model.Project{ID: "demo", Repository: "example/repo", DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{State: marshal.Closed, PlanID: "finished-plan", PlanVersion: 1, Settings: marshal.DefaultSettings()}
	for _, id := range []string{"T01", "T02", "T03", "T04"} {
		run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: id, Title: id + " finished task", State: marshal.Merged})
	}
	if _, err := st.SetMarshalRun(ctx, "demo", "older-run", run, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetMarshalRun(ctx, "demo", "finished-run", run, 0); err != nil {
		t.Fatal(err)
	}
	closedAt := time.Date(2026, 11, 21, 10, 15, 0, 0, time.UTC)
	if _, err := st.AppendMarshalDecision(ctx, events.Event{ID: "close-finished-run", Type: events.EventTypeMarshalRunClosed, RunID: "finished-run", At: closedAt, Data: map[string]any{"target": "main", "commit": "abc123"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w := activeGoalBoardWorkspace(t, st, "fresh-session")
	defer w.Close()
	// The startup architecture follower reads even when this session has no goal.
	w.refreshActiveGoal(ctx)
	b := w.webBoardFrame()
	f := webboard.FromBoard(b)
	if !strings.Contains(f.NowLine.Work, "Last run: done · 4 of 4 merged") || len(f.Tasks) != 4 {
		t.Fatalf("reopened Board lost result: work=%q tasks=%d", f.NowLine.Work, len(f.Tasks))
	}
	if !f.LastRun || f.Top.Run != "finished-run" || !strings.Contains(f.NowLine.Work, closedAt.Local().Format("2006-01-02 15:04")) {
		t.Fatalf("last result metadata missing: %+v", f)
	}
	if len(f.Keys) != 0 {
		t.Fatalf("historical tasks have actions: %+v", f.Keys)
	}
	for _, task := range f.Tasks {
		if task.State != "merged" {
			t.Fatalf("task = %+v", task)
		}
	}
	if w.marshalPanel() != nil {
		t.Fatal("history became an active panel")
	}
	if !strings.Contains(homeNow(b), "Last run: done") {
		t.Fatalf("terminal home: %q", homeNow(b))
	}
	saved, err := st.GetMarshalRun(ctx, "demo", "finished-run")
	if err != nil || saved.Revision != 1 {
		t.Fatalf("history mutated run: %+v %v", saved, err)
	}
	// A new goal takes priority over history before it has tasks.
	w.mu.Lock()
	w.state.Goal = model.GoalContract{ID: "new-goal", OriginalRequest: "build something new"}
	w.mu.Unlock()
	planning := w.webBoardFrame()
	if planning.LastRun || len(planning.Tasks) != 0 {
		t.Fatal("history hid new planning")
	}
	w.mu.Lock()
	w.state.Goal = model.GoalContract{}
	w.mu.Unlock()
	// An active run takes priority over the saved result.
	active := run
	active.State = marshal.Dispatching
	active.Tasks = []marshal.Task{{PlanTaskID: "new-task", State: marshal.Queued}}
	if _, err := st.SetMarshalRun(ctx, "demo", "active-run", active, 0); err != nil {
		t.Fatal(err)
	}
	w.refreshActiveGoal(ctx)
	if w.lastRun.Load() != nil {
		t.Fatal("stored active run did not displace history")
	}
	w.setMarshalPanel(newMarshalPanel("active-run", "codex", active, ""))
	f = webboard.FromBoard(w.webBoardFrame())
	if len(f.Tasks) != 1 || f.Tasks[0].ID != "new-task" || strings.Contains(f.NowLine.Work, "Last run:") {
		t.Fatalf("active run hidden by history: %+v", f)
	}
}

func TestManualBoardRunScope(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "board.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(ctx, model.Project{ID: "demo", Repository: "example/repo", DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("RUN-%d", i)
		old := marshal.Run{State: marshal.Closed, PlanID: id + "-plan", PlanVersion: 1, Settings: settings,
			Tasks: []marshal.Task{{PlanTaskID: fmt.Sprintf("old-task-%d", i), Title: "Earlier task", State: marshal.Merged}}}
		if _, err := st.SetMarshalRun(ctx, "demo", id, old, 0); err != nil {
			t.Fatal(err)
		}
	}
	const runID = "RUN-4"
	latest := marshal.Run{State: marshal.Dispatching, PlanID: "new-plan", PlanVersion: 1, Settings: settings,
		Tasks: []marshal.Task{{PlanTaskID: "new-task", Title: "Current task", State: marshal.Queued}}}
	w := activeGoalBoardWorkspace(t, st, "fresh-session")
	defer w.Close()
	w.setMarshalPanel(newMarshalPanel(runID, "codex", latest, ""))
	w.refreshActiveGoal(ctx)
	b := w.boardV2()
	f := webboard.FromBoard(w.webBoardFrame())
	t.Run("TerminalCurrentTasksAndProgress", func(t *testing.T) {
		if marshal.ManualSafeguardsOptional {
			if len(b.Tasks) != 1 || b.Tasks[0].ID != "new-task" || b.Plan.Done != 0 || b.Plan.Total != 1 ||
				!strings.Contains(homeNow(b), "1 queued (0/1 done)") {
				t.Fatalf("terminal Now=%q, tasks=%+v, plan=%+v", homeNow(b), b.Tasks, b.Plan)
			}
		} else if len(b.Tasks) != 4 || b.Plan.Total != 4 || b.Plan.Done != 3 {
			t.Fatalf("governed terminal tasks=%+v, plan=%+v", b.Tasks, b.Plan)
		}
	})
	t.Run("WebCurrentTasksAndProgress", func(t *testing.T) {
		if marshal.ManualSafeguardsOptional {
			if len(f.Tasks) != 1 || f.Tasks[0].ID != "new-task" || f.Plan.Done != 0 || f.Plan.Total != 1 || f.NowLine.Work != "1 queued" {
				t.Fatalf("Web Now=%q, tasks=%+v, plan=%+v", f.NowLine.Work, f.Tasks, f.Plan)
			}
		} else if len(f.Tasks) != 4 || f.Plan.Total != 4 || f.Plan.Done != 3 {
			t.Fatalf("governed Web tasks=%+v, plan=%+v", f.Tasks, f.Plan)
		}
	})

	summary := ""
	if marshal.ManualSafeguardsOptional {
		summary = "3 earlier runs · 3 tasks merged"
	}
	t.Run("TerminalEarlierRunsSummary", func(t *testing.T) {
		rows := StripANSI(strings.Join(renderHome(boardVisual{}, b, homePrimary{}, 120, 40), "\n"))
		if b.NowLine.EarlierRuns != summary || summary != "" && strings.Contains(rows, summary) {
			t.Fatalf("terminal summary=%q, rendered:\n%s", b.NowLine.EarlierRuns, rows)
		}
	})
	t.Run("WebEarlierRunsSummary", func(t *testing.T) {
		if f.NowLine.EarlierRuns != summary {
			t.Fatalf("Web earlier runs = %q, want %q", f.NowLine.EarlierRuns, summary)
		}
	})

	t.Run("AutoPreservesExistingRunList", func(t *testing.T) {
		auto := latest
		auto.Settings.WorkMode = marshal.WorkModeAuto
		w.setMarshalPanel(newMarshalPanel(runID, "codex", auto, ""))
		f := webboard.FromBoard(w.webBoardFrame())
		if f.NowLine.EarlierRuns != "" || len(f.Tasks) != 4 || f.Plan.Done != 3 || f.Plan.Total != 4 {
			t.Fatalf("Auto history changed: Now=%+v, tasks=%+v, plan=%+v", f.NowLine, f.Tasks, f.Plan)
		}
	})

	latest.State, latest.Tasks[0].State = marshal.Closed, marshal.Merged
	if _, err := st.SetMarshalRun(ctx, "demo", runID, latest, 0); err != nil {
		t.Fatal(err)
	}
	w.setMarshalPanel(nil)
	w.refreshActiveGoal(ctx)
	b = w.boardV2()
	f = webboard.FromBoard(w.webBoardFrame())
	w.refreshPlan(ctx)
	if tasks := w.paintPlanState().Snap.Overview.Tasks; len(tasks) != 4 || tasks[1].ID != "RUN-3/old-task-3" {
		t.Fatalf("Plan view omitted the earlier task: %+v", tasks)
	}
	want := 4
	if marshal.ManualSafeguardsOptional {
		want = 1
	}
	t.Run("TerminalStoredLastRun", func(t *testing.T) {
		if !b.LastRun || b.NowLine.EarlierRuns != summary || len(b.Tasks) != want || b.Plan.Done != want || b.Plan.Total != want ||
			marshal.ManualSafeguardsOptional && !strings.HasPrefix(homeNow(b), "Last run:") {
			t.Fatalf("terminal history Now=%q, tasks=%+v, plan=%+v, last=%v", homeNow(b), b.Tasks, b.Plan, b.LastRun)
		}
	})
	t.Run("WebStoredLastRun", func(t *testing.T) {
		if !f.LastRun || f.NowLine.EarlierRuns != summary || len(f.Tasks) != want || f.Plan.Done != want || f.Plan.Total != want ||
			marshal.ManualSafeguardsOptional && !strings.HasPrefix(f.NowLine.Work, "Last run:") {
			t.Fatalf("Web history Now=%q, tasks=%+v, plan=%+v, last=%v", f.NowLine.Work, f.Tasks, f.Plan, f.LastRun)
		}
	})
}

func TestManualFinalMergeKeepsLastRunUntilNextGoal(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		settings := marshal.DefaultSettings()
		settings.WorkMode = marshal.WorkModeManual
		p := newMarshalPanel("closed", "claude", marshal.Run{State: marshal.Closed, Settings: settings}, "")
		w := &Workspace{}
		w.manualModeSeen.Store(true)
		state := UIState{Marshal: p}
		if w.currentFlowPanel(state) != p || closedManualFlowPanel(p) {
			t.Fatal("governed changed the presentation of a published closed panel")
		}
		state.Goal = model.GoalContract{ID: "next-goal", OriginalRequest: "Build something next"}
		if w.currentFlowPanel(state) != nil {
			t.Fatal("governed no longer prefers an active goal over the closed panel")
		}
		return
	}

	testManualFinalMergeKeepsLastRun(t, false)
}

func TestGeneratedManualTasksFinalMergeKeepsLastRun(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("Manual task generation with a separate request is available in the default edition")
	}
	testManualFinalMergeKeepsLastRun(t, true)
}

func testManualFinalMergeKeepsLastRun(t *testing.T, generated bool) {
	t.Helper()
	w, rt := receiptTestWorkspace(t, "default-session")
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.refreshBoardSettings(ctx)
	if !w.manualModeSeen.Load() {
		t.Fatal("the Board did not load Manual mode")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkRoleFixture(t, w, "claude", "claude 1.0.0")
	script := roleCLI("claude 1.0.0") + `
set -eu
printf done > result.txt
git add result.txt
git -c commit.gpgsign=false commit -qm 'Worker result'
printf '%s\n' '{"type":"result","subtype":"success","result":"Wrote result.txt"}'
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.provider = "claude"
	m.mu.Unlock()
	order := app.ManualOrder{Title: "Generate result.txt", Files: []string{"result.txt"}, Check: "test -f result.txt"}
	goalText, taskID := order.Title, "order-1"
	if generated {
		goalText, taskID = "Ship a working example", "result"
		if _, err := w.manualPlanningCommand(ctx, "goal", goalText, nil); err != nil {
			t.Fatal(err)
		}
		const request = "Write the example result file"
		const tasks = `{"tasks":[{"id":"result","title":"Write result.txt","criteria":["result exists"],"paths":["result.txt"],"worker":"claude","mode":"native","checks":[{"command":"test -f result.txt","criteria":["result exists"]}],"instructions":"Write result.txt.","control":"free","expected_output":"result.txt"}]}`
		manualTestModelWithTasks(t, w, tasks, request)
		if reply, err := w.ExecuteCommand(ctx, "/marshal tasks "+request); err != nil || !strings.Contains(reply, "Tasks saved") {
			t.Fatalf("tasks = %q, %v", reply, err)
		}
		if p := w.marshalPanel(); p == nil || p.run.GoalBinding != request {
			t.Fatal("generated run did not bind its display text to the task request")
		}
		if reply, err := w.ExecuteCommand(ctx, "/marshal build "+taskID); err != nil {
			t.Fatalf("build = %q, %v", reply, err)
		}
	} else if reply, err := w.manualOrderCommand(ctx, order); err != nil || !strings.Contains(reply, "added to a new run") {
		t.Fatalf("order = %q, %v", reply, err)
	}
	goal := w.GetUIState().Goal
	if goal.ID == "" || goal.OriginalRequest != goalText {
		t.Fatalf("saved goal did not reach Board state: %+v", goal)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p := w.marshalPanel()
		if p != nil && len(p.Tasks) == 1 && p.Tasks[0].State == marshal.HandedIn {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Manual build did not publish its hand-in: %s", w.GetUIState().LastOutput)
		}
	}
	// v0.8.6 / v0.8.13: with no run-wide final check set, the delivery after
	// a merge whose own check passed reads "Delivered. Your check passed
	// again at merge." (app.ManualDeliveryNoFinalCheck).
	if reply, err := w.manualRunCommand(ctx, "merge", []string{taskID}); err != nil || !strings.HasPrefix(reply, app.ManualDeliveryNoFinalCheck) || !strings.Contains(reply, "Your check passed again at merge.") {
		t.Fatalf("merge = %q, %v", reply, err)
	}
	if p := w.marshalPanel(); p == nil || p.State != marshal.Closed {
		t.Fatal("final merge did not publish a closed panel")
	}
	if w.lastRun.Load() != nil || w.closedGoal.Load() != nil || w.GetUIState().Goal.ID != goal.ID {
		t.Fatal("fixture must exercise the closed panel with its goal still loaded before any history refresh")
	}

	t.Run("TerminalLastRun", func(t *testing.T) {
		b := w.boardV2()
		if !b.LastRun || !strings.HasPrefix(homeNow(b), "Last run: 1 of 1 tasks merged") ||
			len(b.Tasks) != 1 || b.Tasks[0].ID != taskID || b.Tasks[0].State != "merged" || b.Plan.Done != 1 || b.Plan.Total != 1 {
			t.Fatalf("terminal after merge: %q, tasks=%+v, plan=%+v", homeNow(b), b.Tasks, b.Plan)
		}
	})
	checkWeb := func(t *testing.T, w *Workspace) {
		t.Helper()
		f := webboard.FromBoard(w.webBoardFrame())
		if !f.LastRun || !strings.HasPrefix(f.NowLine.Work, "Last run: 1 of 1 tasks merged") ||
			len(f.Tasks) != 1 || f.Tasks[0].ID != taskID || f.Tasks[0].State != "merged" || f.Plan.Done != 1 || f.Plan.Total != 1 {
			t.Fatalf("Web after merge: last=%v, work=%q, tasks=%+v, plan=%+v", f.LastRun, f.NowLine.Work, f.Tasks, f.Plan)
		}
	}
	t.Run("WebLastRun", func(t *testing.T) { checkWeb(t, w) })
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	board, err := StartHostBoard(ctx, rt, host)
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	t.Run("HostedWebLastRunAfterRefresh", func(t *testing.T) {
		if board.workspace.GetUIState().Goal.ID != goal.ID || board.workspace.marshalPanel() == nil {
			t.Fatal("hosted Board did not load the closed panel and its goal")
		}
		checkWeb(t, board.workspace)
	})

	if generated {
		t.Run("StoredLastRunAndGoalRevision", func(t *testing.T) {
			state := w.GetUIState()
			state.Goal.Revision++
			if w.currentFlowPanel(state) != nil {
				t.Fatal("closed panel still matches a newer revision of the same goal")
			}
			w.readClosedGoal(ctx)
			if !w.goalDelivered(goal) || w.goalDelivered(state.Goal) {
				t.Fatal("stored run did not identify the delivered goal revision")
			}
			w.setMarshalPanel(nil)
			defer w.setMarshalPanel(state.Marshal)
			checkWeb(t, w)
		})
	}

	if _, err := w.manualPlanningCommand(ctx, "goal", goalText, nil); err != nil {
		t.Fatal(err)
	}
	t.Run("NextGoalTakesOverEvenWithTheSameTitle", func(t *testing.T) {
		next := w.GetUIState().Goal
		if next.ID == "" || next.ID == goal.ID {
			t.Fatal("a new goal was not loaded into Board state")
		}
		b := w.boardV2()
		f := webboard.FromBoard(w.webBoardFrame())
		if b.LastRun || b.Top.Run != "" || len(b.Tasks) != 0 || b.Plan.Title != goalText ||
			f.LastRun || f.Top.Run != "" || len(f.Tasks) != 0 || f.Plan.Title != goalText {
			t.Fatalf("terminal or Web still selects the closed run: terminal=%+v web=%+v", b.Top, f.Top)
		}
		w.readClosedGoal(ctx)
		if f := webboard.FromBoard(w.webBoardFrame()); f.LastRun || f.Top.Run != "" || f.Plan.Title != goalText {
			t.Fatalf("history refresh displaced the next goal: %+v", f.Top)
		}
		if err := board.workspace.RefreshState(ctx); err != nil {
			t.Fatal(err)
		}
		board.workspace.refreshHostBoardRun(ctx)
		if f := webboard.FromBoard(board.workspace.webBoardFrame()); f.LastRun || f.Top.Run != "" || f.Plan.Title != goalText {
			t.Fatalf("hosted Web Board still selects the closed run: %+v", f.Top)
		}
	})
}
