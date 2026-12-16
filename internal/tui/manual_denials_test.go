package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestManualDenialSurfaces(t *testing.T) {
	const task = "order-12"
	reason := "agy was not allowed to read ~/work/acme-specs/rules.txt (read_file), so it stopped without changes. "
	if marshal.ManualSafeguardsOptional {
		reason += "To allow it: /marshal settings worker-read-dirs ~/work/acme-specs, then /marshal build order-12."
	} else {
		reason += "This edition does not let workers run commands; Marshal runs the checks at hand-in."
	}
	want := task + " build failed: " + reason
	var in flowIn
	in.run.Settings.WorkMode = marshal.WorkModeManual
	in.run.Tasks = []marshal.Task{{PlanTaskID: task, State: marshal.Returned, HandInNote: want}}
	in.v.board.Events = []events.Event{{Sequence: 1, Type: events.EventTypeMarshalTaskReturned, TaskID: task, Data: map[string]any{app.ManualBuildFailureKey: reason, "review_return_notice": "Task was returned"}}}
	in.v.board.Activity = []boardmodel.ActivityLine{{Seq: 1, TaskID: task, Type: events.EventTypeMarshalTaskReturned}}
	feed := flowActivity(in)
	if len(feed) != 1 || feed[0].Text != want {
		t.Fatalf("feed = %+v", feed)
	}
	t.Log("Board", feed[0].Text)
	wait := manualTaskWaiting(in, boardmodel.TaskRow{ID: task, State: boardmodel.TaskRework}, nil, nil)
	b := vm.Board{Tasks: []vm.Task{{ID: task, State: "waiting", Waiting: wait}}}
	webHandInNotes(b.Tasks)
	frame := webboard.FromBoard(b)
	if got := frame.Tasks[0].Note; got != want {
		t.Fatalf("Web note = %q", got)
	} else {
		t.Log("Web", got)
	}
	var w Workspace
	w.markChatOrdered("run", task)
	w.chatResults.running = true // Inspect the queued reply without starting a poster.
	w.noteChatBuildFailed("run", task, reason)
	if len(w.chatResults.waiting) != 1 {
		t.Fatal("missing chat failure")
	}
	if got := w.chatResults.waiting[0].text; got != want {
		t.Fatal(got)
	} else {
		t.Log("Chat", got)
	}
}
