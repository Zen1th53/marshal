package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
)

func TestDirectDispatchRefillsClaudeBeforeReview(t *testing.T) {
	for _, count := range []int{3, 4} {
		t.Run(strconv.Itoa(count)+" independent tasks", func(t *testing.T) {
			directClaudeRefill(t, count)
		})
	}
}

// B frees one slot for C. With four tasks, keep B's primary review open
// until C hands in so D has a free slot before B's cross-review.
type directRefillModel struct {
	marshalFakeModel
	cCollected <-chan struct{}
}

func (m directRefillModel) Review(ctx context.Context, task marshal.Task, h marshal.HandIn, control marshal.Control) (marshal.Review, error) {
	if task.PlanTaskID == "b" && m.cCollected != nil {
		select {
		case <-m.cCollected:
		case <-ctx.Done():
			return marshal.Review{}, ctx.Err()
		}
	}
	return m.marshalFakeModel.Review(ctx, task, h, control)
}

func directClaudeRefill(t *testing.T, count int) {
	t.Helper()
	s, _ := marshalFixture(t, count)
	fake := s.Model.(marshalFakeModel)
	for i := range fake.draft.Tasks {
		fake.draft.Tasks[i].Worker = "claude"
		fake.draft.Tasks[i].DependsOn = nil
		fake.draft.Plan.Tasks[i].DependsOn = nil
	}
	graph, err := plan.BuildGraph(fake.draft.Plan.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	fake.draft.Plan.Graph = graph
	var cCollected chan struct{}
	if count == 4 {
		cCollected = make(chan struct{})
	}
	s.Model = directRefillModel{fake, cCollected}
	release := make(chan struct{})
	s.Drivers["claude"] = driver.Governed{Provider: "claude",
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		},
		Run: func(ctx context.Context, r driver.Request) ([]marshal.CommandRecord, error) {
			id := r.Task.PlanTaskID
			if id == "a" {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
				}
			}
			return nil, os.WriteFile(filepath.Join(r.Worktree, id+".txt"), []byte(id), 0600)
		}}
	s.ModelProvider = "claude"
	crossReview := s.CrossReview
	var initial, duringReview, reviewedB bool
	var atReview []marshal.TaskState
	s.CrossReview = func(ctx context.Context, task marshal.Task, h marshal.HandIn, control marshal.Control) (marshal.Review, string, error) {
		if task.PlanTaskID == "b" && !reviewedB {
			reviewedB = true
			run, _, err := s.load(ctx, "run")
			if err != nil {
				return marshal.Review{}, "", err
			}
			for _, task := range run.Tasks {
				atReview = append(atReview, task.State)
			}
			duringReview = run.Tasks[0].State == marshal.Dispatched && run.Tasks[1].State == marshal.HandedIn &&
				run.Tasks[count-1].State != marshal.Queued
			close(release)
		}
		return crossReview(ctx, task, h, control)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	next := 1 // A stays blocked, so B and then C free the slots.
	run, err := executeToDelivery(t, s, ctx, "run", marshalBrief, func(run marshal.Run) {
		active := 0
		for _, task := range run.Tasks {
			if task.State == marshal.Dispatched {
				active++
			}
		}
		if active > 2 {
			t.Errorf("Claude worker cap of two was exceeded: %d dispatched", active)
		}
		// Check the first observation after each collection, before its review
		// can start. Signal on collection even if the refill was missed.
		if next+1 < count && run.Tasks[next].State == marshal.HandedIn {
			if replacement := run.Tasks[next+1]; replacement.State != marshal.Dispatched {
				t.Errorf("after %s handed in, %s is %s, want dispatched", run.Tasks[next].PlanTaskID, replacement.PlanTaskID, replacement.State)
			}
			if next == 2 {
				close(cCollected)
			}
			next++
		}
		if run.Tasks[0].State == marshal.Dispatched && run.Tasks[1].State == marshal.Dispatched &&
			run.Tasks[2].State == marshal.Queued {
			initial = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if next != count-1 {
		t.Errorf("observed %d of %d refills", next-1, count-2)
	}
	if !initial || !duringReview {
		t.Fatalf("initial Claude cap respected: %v, last worker dispatched before b's cross-review: %v (%v)", initial, duringReview, atReview)
	}
	for _, task := range run.Tasks {
		if task.State != marshal.Merged {
			t.Fatalf("%s: got %s, want merged", task.PlanTaskID, task.State)
		}
	}
}
