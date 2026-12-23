package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestBoardCommandEventSaysWhoDidWhatAndTheAnswer(t *testing.T) {
	got := boardCommandEvent("/marshal build t1", "Building t1 with claude.\nIts worker started.", nil)
	if got != "The owner gave /marshal build t1 on the Board: Building t1 with claude. Its worker started." {
		t.Fatalf("command event = %q", got)
	}
	failed := boardCommandEvent("/marshal merge t2", "", plainSentence("task t2 waits for overlapping task t1.", errors.New("x")))
	if failed != "The owner gave /marshal merge t2 on the Board; it failed: task t2 waits for overlapping task t1." {
		t.Fatalf("failed command event = %q", failed)
	}
	if got := boardCommandStartEvent("/marshal build t1"); got != "The owner started /marshal build t1 on the Board." {
		t.Fatalf("start event = %q", got)
	}
	if boardCommandStartEvent("/marshal web") != "" || boardCommandStartEvent("/help") != "" {
		t.Fatal("start event for a command that changes no task")
	}
	if boardCommandEvent("  ", "x", nil) != "" {
		t.Fatal("empty command recorded")
	}
}

func TestTaskChangeEventsNameEveryChange(t *testing.T) {
	prev := &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{
		{PlanTaskID: "t1", State: marshal.Dispatched},
		{PlanTaskID: "t2", State: marshal.HandedIn, ResultCommit: "a"},
		{PlanTaskID: "t3", State: marshal.Accepted},
		{PlanTaskID: "t4", State: marshal.Queued},
	}}}
	cur := &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{
		{PlanTaskID: "t1", State: marshal.HandedIn},
		{PlanTaskID: "t2", State: marshal.HandedIn, ResultCommit: "b"},
		{PlanTaskID: "t3", State: marshal.Merged},
		{PlanTaskID: "t4", State: marshal.Escalated, EscalationReason: "build timed out after 15m"},
		{PlanTaskID: "t5", State: marshal.Queued},
	}}}
	got := strings.Join(taskChangeEvents(prev, cur), "\n")
	want := strings.Join([]string{
		"Task t1: building -> built, its hand-in waits for review or merge.",
		"Task t2 has a new hand-in: built, its hand-in waits for review or merge.",
		"Task t3: accepted by review -> merged.",
		"Task t4: not built -> stopped, waits for the owner (build timed out after 15m).",
		"Task t5 added: not built.",
	}, "\n")
	if got != want {
		t.Fatalf("task events:\n%s\nwant:\n%s", got, want)
	}
	if again := taskChangeEvents(cur, cur); len(again) != 0 {
		t.Fatalf("unchanged panel gave events: %q", again)
	}
	if first := taskChangeEvents(nil, cur); len(first) != 0 {
		t.Fatalf("first panel gave events: %q", first)
	}
}

// Dogfood D26/D27: a Board command that ends without an answer still
// answers, with the task's state now.
func TestBoardCommandWithoutAnswerStillAnswers(t *testing.T) {
	w := &Workspace{}
	w.state.Marshal = &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "t1", State: marshal.HandedIn}}}}
	w.recordCommandResult("/marshal merge t1", "", nil)
	if got := w.state.LastOutput; got != "/marshal merge t1 finished. Task t1 is now built, its hand-in waits for review or merge. r then Enter on its row shows its card." {
		t.Fatalf("answer = %q", got)
	}
	w.chatFeed.writer.Wait()
}

func TestChatFeedRedactsAndCapsWorkerText(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	mk := func(reason string) (*MarshalPanel, *MarshalPanel) {
		prev := &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "t1", State: marshal.Dispatched}}}}
		cur := &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "t1", State: marshal.Escalated, EscalationReason: reason}}}}
		return prev, cur
	}
	prev, cur := mk("needs token " + secret + " " + strings.Repeat("y", 500))
	feed := taskChangeFeed(prev, cur)
	if len(feed) != 1 || !feed[0].Reported {
		t.Fatalf("worker-sourced line not marked: %+v", feed)
	}
	if n := len([]rune(feed[0].Text)); n > 260 {
		t.Fatalf("reason not capped: %d runes", n)
	}
	prev2, cur2 := mk("")
	if f := taskChangeFeed(prev2, cur2); len(f) != 1 || f[0].Reported {
		t.Fatalf("line without worker text marked: %+v", f)
	}
}
