//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// The task card, the lane and the Activity line carry the worker's
// provider, model and effort; a task whose worker nobody chose a model for
// shows the provider alone, as before.
func TestBoardShowsTaskWorkerProviderModelAndEffort(t *testing.T) {
	run := flowRun(marshal.Dispatching, 3, 0, 2)
	run.Tasks[0].Worker = "codex"
	run.Tasks[0].WorkerChoice = &marshal.WorkerChoice{Provider: "codex", Model: "gpt-6.2-sol", Effort: "high", ModelArg: "gpt-6.2-sol", EffortArg: "high"}
	// A choice made for another worker than the task's current one is not shown.
	run.Tasks[1].WorkerChoice = &marshal.WorkerChoice{Provider: "codex", Model: "gpt-6.2-sol", Effort: "low", ModelArg: "gpt-6.2-sol", EffortArg: "low"}
	run.Tasks[2].Worker = "agy"
	run.Tasks[2].WorkerChoice = &marshal.WorkerChoice{Provider: "agy", Model: "gemini-4-neon", Effort: "high", ModelArg: "gemini-4-neon-high"}
	workers := []boardmodel.Worker{
		{ID: "codex-1", Provider: "codex", TaskID: "T01", Heartbeat: true, Started: flowNow.Add(-2 * time.Minute), Beat: flowNow},
		{ID: "claude-1", Provider: "claude", TaskID: "T02", Heartbeat: true, Started: flowNow.Add(-time.Minute), Beat: flowNow},
	}
	chosen := map[string]any{"worker": "codex", "model": "gpt-6.2-sol", "effort": "high"}
	evs := []events.Event{
		{Sequence: 1, RunID: "R-1", TaskID: "T01", Type: events.EventTypeMarshalTaskReassigned, At: flowNow.Add(-3 * time.Minute), Data: chosen},
		{Sequence: 2, RunID: "R-1", TaskID: "T01", Type: events.EventTypeMarshalTaskDispatched, At: flowNow.Add(-2 * time.Minute), Data: chosen},
		{Sequence: 3, RunID: "R-1", TaskID: "T02", Type: events.EventTypeMarshalTaskDispatched, At: flowNow.Add(-time.Minute), Data: map[string]any{"worker": "claude"}},
	}
	in := flowWith(run, evs, workers)
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: flowNow}

	// The task card.
	tasks := flowTasks(in)
	if len(tasks) != 3 {
		t.Fatalf("tasks = %+v", tasks)
	}
	for i, want := range [][4]string{
		{"codex", "gpt-6.2-sol", "high", "codex gpt-6.2-sol high"},
		{"claude", "", "", "claude"},
		{"agy", "gemini-4-neon", "high", "agy gemini-4-neon high"},
	} {
		row := tasks[i]
		if row.Writer != want[0] || row.Model != want[1] || row.Effort != want[2] || row.WriterWords() != want[3] {
			t.Fatalf("task %s shows %q %q %q (%q), want %v", row.ID, row.Writer, row.Model, row.Effort, row.WriterWords(), want)
		}
		idW, stW := taskColumns(tasks)
		if card := StripANSI(strings.Join(v.taskRows(row, flowNow, idW, stW, 200), "\n")); !strings.Contains(card, "by "+want[3]) {
			t.Fatalf("card of %s = %q, want %q", row.ID, card, "by "+want[3])
		}
	}
	if words := (vm.Task{Writer: "opencode"}).WriterWords(); words != "opencode" {
		t.Fatalf("worker with no model or effort = %q", words)
	}

	// The lane.
	lanes := flowLanes(in).Items
	if len(lanes) != 2 {
		t.Fatalf("lanes = %+v", lanes)
	}
	for _, lane := range lanes {
		text := StripANSI(laneText(v, lane, flowNow))
		switch lane.Name {
		case "codex-1":
			if lane.Provider != "codex" || lane.Model != "gpt-6.2-sol" || lane.Effort != "high" || !strings.Contains(text, "codex/gpt-6.2-sol high") {
				t.Fatalf("codex lane = %+v, shown as %q", lane, text)
			}
		case "claude-1":
			if lane.Provider != "claude" || lane.Model != "" || lane.Effort != "" || strings.Contains(text, "gpt-6.2-sol") {
				t.Fatalf("claude lane = %+v, shown as %q", lane, text)
			}
		default:
			t.Fatalf("unexpected lane %+v", lane)
		}
	}

	// The Activity lines of the move and of the start.
	var moved, started, plain bool
	activity := flowActivity(in)
	for _, e := range activity {
		switch {
		case strings.HasPrefix(e.Text, "T01 moved to codex gpt-6.2-sol high"):
			moved = true
		case e.Text == "T01 started on codex gpt-6.2-sol high":
			started = true
		case strings.HasPrefix(e.Text, "T02 started") && !strings.Contains(e.Text, " on "):
			plain = true
		}
	}
	if !moved || !started || !plain {
		t.Fatalf("activity = %+v", activity)
	}
	// A move or a start recorded without a model reads as before.
	if e, ok := activityEvent(boardmodel.ActivityLine{Type: events.EventTypeMarshalTaskReassigned, TaskID: "T05"}); !ok || e.Text != "T05 moved to another worker" {
		t.Fatalf("plain move = %+v", e)
	}
	if e, ok := activityEvent(boardmodel.ActivityLine{Type: events.EventTypeMarshalTaskDispatched, TaskID: "T05"}); !ok || e.Text != "T05 started" {
		t.Fatalf("plain start = %+v", e)
	}
}
