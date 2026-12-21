package webboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestFrameDecisionIdentity(t *testing.T) {
	id := &vm.DecisionIdentity{Revision: "revision", RunID: "run", TaskID: "task", AttemptID: "attempt", ResultID: strings.Repeat("a", 40)}
	b := vm.Board{Decision: &vm.Decision{Kind: "inbox", Title: "unrelated", Revision: id.Revision, Link: "private-link", Refs: []string{"private-ref"}}}
	before := FromBoard(b)
	b.Decision.Identity = id
	f := FromBoard(b)
	if CardID(before) != CardID(f) {
		t.Fatal("evidence changed action identity")
	}
	body, err := json.Marshal(f.Console.Attention)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 6 || fields["kind"] != "decision" || fields["runId"] != id.RunID || fields["taskId"] != id.TaskID || fields["attemptId"] != id.AttemptID || fields["resultId"] != id.ResultID {
		t.Fatalf("unexpected projection: %s", body)
	}
	absent := func() {
		t.Helper()
		f := FromBoard(b)
		if f.Decision == nil || f.Decision.Title != "unrelated" {
			t.Fatal("unrelated card removed")
		}
		checkNoAttentionIdentity(t, f)
	}
	b.Decision.Revision = "replacement"
	absent()
	b.Decision.Revision = id.Revision
	id.AttemptID = ""
	absent()
	id.AttemptID = "attempt"
	id.ResultID = "/private-result"
	absent()
	id.ResultID = ""
	id.TaskID = "/private-task"
	absent()
	id.TaskID = "task"
	b.Decision.AnswerPending = true
	absent()
	b.Decision = &vm.Decision{Kind: "ask", Title: "unrelated", Revision: "new"}
	b.OwnerTurn = &vm.DecisionIdentity{RunID: "run", TaskID: "task", AttemptID: "attempt"}
	b.Home.Source = vm.AttentionOwner
	absent()
}

func TestFrameOwnerTurnIdentity(t *testing.T) {
	for _, source := range []vm.AttentionKind{vm.AttentionOwner, vm.AttentionInbox} {
		b := vm.Board{Home: vm.HomeFacts{Source: source}, OwnerTurn: &vm.DecisionIdentity{RunID: "run", TaskID: "task", AttemptID: "one", ResultID: strings.Repeat("a", 40)}}
		a := FromBoard(b).Console.Attention
		if a == nil || a.Kind != string(source) || a.TaskID != "task" || a.AttemptID != "one" {
			t.Fatal("missing selected turn")
		}
		b.OwnerTurn.AttemptID = "two"
		if FromBoard(b).Console.Attention.AttemptID != "two" || a.AttemptID != "one" {
			t.Fatal("mutated previous frame")
		}
		b.Paused = &vm.Paused{}
		checkNoAttentionIdentity(t, FromBoard(b))
		b.Paused = nil
		b.OwnerTurn = nil
		checkNoAttentionIdentity(t, FromBoard(b))
	}
}

func checkNoAttentionIdentity(t *testing.T, f Frame) {
	t.Helper()
	body, err := json.Marshal(f.Console)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"runId", "taskId", "attemptId", "resultId", "private-"} {
		if strings.Contains(string(body), key) {
			t.Fatalf("disclosed %s: %s", key, body)
		}
	}
}
