package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// With the place in the record where the owner left, the line counts what came
// after it: finished tasks, tasks that failed (each once) and what waits now.
func TestWelcomeCountsSinceTheOwnerLeft(t *testing.T) {
	left := events.Sequence(10)
	event := func(seq events.Sequence, kind events.EventType, task string, data map[string]any) events.Event {
		return events.Event{Sequence: seq, Type: kind, TaskID: task, Data: data}
	}
	failed := map[string]any{app.ManualBuildFailureKey: "the check failed"}
	board := reviewBoard()
	board.Events = []events.Event{
		event(9, events.EventTypeMarshalTaskReturned, "t1", failed), // before
		event(11, events.EventTypeMarshalTaskReturned, "t4", failed),
		event(12, events.EventTypeMarshalTaskReturned, "t4", failed), // the same task again
		event(13, events.EventTypeMarshalEscalated, "t3", map[string]any{"counted": false}),
		event(14, events.EventTypeMarshalTaskHandedIn, "t2", nil), // its checks were skipped or passed
	}
	const rest = " 3 of 4 tasks are done; styles.css is under review."
	for _, c := range []struct {
		name    string
		seen    boardSeen
		stale   bool
		waiting int
		want    string
	}{
		{"all three", boardSeen{Run: "RUN-deadbeef", Done: 1, Seq: &left}, false, 1, "While you were away: 2 tasks finished, 1 task failed, 1 decision waits." + rest},
		{"two wait", boardSeen{Run: "RUN-deadbeef", Done: 3, Seq: &left}, false, 2, "While you were away: 1 task failed, 2 decisions wait." + rest},
		{"another run", boardSeen{Run: "RUN-other", Done: 1, Seq: &left}, false, 1, "Welcome back." + rest},
		{"an old record", boardSeen{Run: "RUN-deadbeef", Done: 2}, false, 1, "Welcome back. 1 more task finished since you left;" + rest},
		{"a stale Board", boardSeen{Run: "RUN-deadbeef", Done: 1, Seq: &left}, true, 1, "Welcome back." + rest},
	} {
		b := board
		b.Stale = c.stale
		if got := welcomeWithInbox(b, &c.seen, c.waiting, nil); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	end := events.Sequence(14)
	if got, want := welcomeWithInbox(board, &boardSeen{Run: "RUN-deadbeef", Done: 3, Seq: &end}, 0, nil), "Welcome back."+rest; got != want {
		t.Errorf("nothing happened: %q", got)
	}
}

// A hand-in counts as failed only while its checks say so; an escalation when
// the run counted it.
func TestWelcomeFailedTasks(t *testing.T) {
	b := boardmodel.Board{Events: []events.Event{
		{Sequence: 1, Type: events.EventTypeMarshalEscalated, TaskID: "a", Data: map[string]any{"counted": true}},
		{Sequence: 2, Type: events.EventTypeMarshalTaskHandedIn, TaskID: "b"},
		{Sequence: 3, Type: events.EventTypeMarshalEscalated, Data: map[string]any{"counted": true}}, // of the run, not of a task
	}}
	if n := failedSince(b, []marshal.Task{{PlanTaskID: "b"}}, 0); n != 1 {
		t.Errorf("%d failed, want 1", n)
	}
	if n := failedSince(b, nil, 1); n != 0 {
		t.Errorf("%d failed after the first event, want 0", n)
	}
}
