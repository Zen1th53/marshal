package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// How often a worker was started on a task is counted from the starts that are
// on record, whoever the task belongs to now.
func TestTaskStartsAreCountedFromTheRecord(t *testing.T) {
	started := func(task string) events.Event {
		return events.Event{Type: events.EventTypeMarshalTaskDispatched, TaskID: task}
	}
	reassigned := waitTask("T02", marshal.Dispatched)
	reassigned.Worker = "codex"
	run := marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{waitTask("T01", marshal.Dispatched), reassigned, waitTask("T03", marshal.Queued)}}
	rows := flowTasks(trialFlow(run, []events.Event{started("T01"), started("T02"), started("T02"), started("T02"), {Type: events.EventTypeMarshalTaskMerged, TaskID: "T01"}}, 0, true))
	for id, want := range map[string]int{"T01": 1, "T02": 3, "T03": 0} {
		if row := waitTaskRow(t, rows, id); row.Starts != want {
			t.Errorf("%s was started %d times, want %d", id, row.Starts, want)
		}
	}
}
