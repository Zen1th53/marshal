package store

import (
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// An accepted hand-in goes back to handed in only in the save that closes the
// journal of the merge order that alone had accepted it.
func TestAcceptedHandInGoesBackOnlyWithItsMergeJournal(t *testing.T) {
	journal := func(change func(*marshal.LifecycleOperation)) *marshal.LifecycleOperation {
		op := &marshal.LifecycleOperation{Kind: "merge", TaskID: "task", Merge: &marshal.MergeIntent{Task: "task", Result: "result", OwnerAccepted: true}}
		if change != nil {
			change(op)
		}
		return op
	}
	for name, c := range map[string]struct {
		op        *marshal.LifecycleOperation
		result    string
		stillOpen bool
		allowed   bool
	}{
		"its own journal":          {op: journal(nil), result: "result", allowed: true},
		"no journal":               {result: "result"},
		"accepted by a review":     {op: journal(func(op *marshal.LifecycleOperation) { op.Merge.OwnerAccepted = false }), result: "result"},
		"the merge of another":     {op: journal(func(op *marshal.LifecycleOperation) { op.TaskID, op.Merge.Task = "other", "other" }), result: "result"},
		"another kind of journal":  {op: journal(func(op *marshal.LifecycleOperation) { op.Kind = "check" }), result: "result"},
		"a journal without intent": {op: journal(func(op *marshal.LifecycleOperation) { op.Merge = nil }), result: "result"},
		"another hand-in":          {op: journal(nil), result: "newer"},
		"the journal stays open":   {op: journal(nil), result: "result", stillOpen: true},
	} {
		t.Run(name, func(t *testing.T) {
			prior := marshal.Task{PlanTaskID: "task", Worker: "codex", State: marshal.Accepted, ResultCommit: "result"}
			old := marshal.Run{State: marshal.Reviewing, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{prior}, Operation: c.op}
			next := old
			task := prior
			task.State, task.ResultCommit = marshal.HandedIn, c.result
			next.Tasks = []marshal.Task{task}
			if !c.stillOpen {
				next.Operation = nil
			}
			previous, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkTaskSnapshotWrite(previous, next); (err == nil) != c.allowed {
				t.Fatalf("allowed = %v, want %v (%v)", err == nil, c.allowed, err)
			}
		})
	}
}
