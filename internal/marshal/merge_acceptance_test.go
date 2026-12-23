package marshal

import "testing"

// A merge that ended early takes back only the acceptance of its own order.
func TestUndoMergeAcceptanceKeepsAReviewsAcceptance(t *testing.T) {
	own := MergeIntent{Task: "order-1", Result: "c1", OwnerAccepted: true}
	byReview := own
	byReview.OwnerAccepted = false
	for name, c := range map[string]struct {
		intent *MergeIntent
		task   Task
		want   TaskState
	}{
		"accepted by the merge order": {&own, Task{PlanTaskID: "order-1", ResultCommit: "c1", State: Accepted}, HandedIn},
		"accepted by a review":        {&byReview, Task{PlanTaskID: "order-1", ResultCommit: "c1", State: Accepted}, Accepted},
		"no intent":                   {nil, Task{PlanTaskID: "order-1", ResultCommit: "c1", State: Accepted}, Accepted},
		"another task":                {&own, Task{PlanTaskID: "order-2", ResultCommit: "c1", State: Accepted}, Accepted},
		"a newer hand-in":             {&own, Task{PlanTaskID: "order-1", ResultCommit: "c2", State: Accepted}, Accepted},
		"already merged":              {&own, Task{PlanTaskID: "order-1", ResultCommit: "c1", State: Merged}, Merged},
	} {
		task := c.task
		changed := c.intent.UndoMergeAcceptance(&task)
		if task.State != c.want || changed != (c.want != c.task.State) {
			t.Errorf("%s: changed %v, state %s, want %s", name, changed, task.State, c.want)
		}
	}
	if own.UndoMergeAcceptance(nil) {
		t.Error("a missing task was changed")
	}
}
