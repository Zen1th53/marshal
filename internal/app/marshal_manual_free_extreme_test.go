//go:build !governed

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func waitForOrderWorker(t *testing.T, holding <-chan struct{}, built <-chan error) {
	t.Helper()
	select {
	case <-holding:
	case err := <-built:
		t.Fatalf("order-1 build ended before its worker started: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("order-1 worker never started")
	}
}

func waitForOrderBuild(t *testing.T, built <-chan error) {
	t.Helper()
	select {
	case err := <-built:
		if err != nil {
			t.Fatalf("order-1 build: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("order-1 build did not finish after release")
	}
}

// An order saved during a build joins the same run at once: the build does
// not hold the run while its worker works. Both hand-ins survive, and the
// final merge delivers them together.
func TestManualOrderSaveWaitsForHandInAndDeliversTogether(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	// Hold the first build so the second order arrives during collection.
	release, holding := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	base := service.Drivers["codex"].(manualTestWorker).Governed
	held := base
	held.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.Task.PlanTaskID == "order-1" {
			close(holding)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return base.Run(ctx, req)
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{held}}
	stage := func(runID, name, task string) (string, error) {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(ctx, service, runID, row.Revision, name, task)
	}
	taskState := func(runID string) (marshal.TaskState, marshal.RunState) {
		t.Helper()
		run, err := service.Snapshot(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		return run.Tasks[0].State, run.State
	}
	built := make(chan error, 1)
	go func() {
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
		if err != nil {
			built <- err
			return
		}
		_, err = r.ManualRunStage(ctx, service, first.RunID, row.Revision, "build", first.TaskID)
		built <- err
	}()
	waitForOrderWorker(t, holding, built)

	type savedOrder struct {
		order ManualOrderResult
		err   error
	}
	saved := make(chan savedOrder, 1)
	go func() {
		order, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Instructions: "Create order-2.txt with one line.", Files: []string{"order-2.txt"}})
		saved <- savedOrder{order, err}
	}()
	var result savedOrder
	select {
	case result = <-saved:
	case <-time.After(30 * time.Second):
		t.Fatal("the order save waited behind the running build")
	}
	unblock()
	waitForOrderBuild(t, built)
	second, err := result.order, result.err
	if err != nil || second.RunID != first.RunID || second.TaskID != "order-2" || !second.FollowUp || !second.SkipChecks || second.Title != "Create order-2.txt with one line." {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	if state, _ := taskState(first.RunID); state != marshal.HandedIn {
		t.Fatalf("order-1 after its build = %s", state)
	}
	// An order without a check: since v0.8.11 the build reply says the check
	// did not run and names the next step (set a check); a merge stays allowed.
	if reply, err := stage(second.RunID, "build.skip-tests", second.TaskID); err != nil || !strings.Contains(reply, "Build finished") || !strings.Contains(reply, "check not run") {
		t.Fatalf("order-2 build = %q, %v", reply, err)
	}
	// The owner's uncommitted file in the checkout stays and does not stop
	// the delivery.
	root := r.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "owner-notes.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Merge with no review records the owner's acceptance.
	reply, err := stage(first.RunID, "merge", first.TaskID)
	if err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of a reviewed-by-nobody hand-in = %q, %v", reply, err)
	}
	if state, run := taskState(first.RunID); state != marshal.Merged || run == marshal.Closed {
		t.Fatalf("order-1 after merge = %s/%s", state, run)
	}
	history, err := r.Store().MarshalDecisions(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	recorded := false
	for _, e := range history {
		if e.Type == events.EventTypeMarshalTaskAccepted && e.TaskID == first.TaskID && e.Data["review_omitted"] == true && e.Data["accepted_by"] == ManualMergeAcceptance {
			recorded = true
		}
	}
	if !recorded {
		t.Fatal("the merge order's acceptance is not recorded as an acceptance without review")
	}
	// The final merge delivers both tasks.
	if reply, err := stage(second.RunID, "merge", second.TaskID); err != nil || !manualDelivered(reply) {
		t.Fatalf("merge of the second order = %q, %v", reply, err)
	}
	for _, name := range []string{"order-1.txt", "order-2.txt", "owner-notes.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s is not in the owner's checkout: %v", name, err)
		}
	}
	if out := marshalGit(t, root, "status", "--porcelain", "--", "owner-notes.txt"); !strings.Contains(out, "owner-notes.txt") {
		t.Fatalf("the owner's own file changed state: %q", out)
	}
	// Close is optional: asked for anyway, it only says the run is delivered.
	// Since v0.8.6 a delivery without a final check reads "Delivered." (since
	// MPROD2 followed by the branch the work is on).
	if reply, err := stage(first.RunID, "close", ""); err != nil || !manualDelivered(reply) && !strings.Contains(reply, "already delivered") {
		t.Fatalf("close after delivery = %q, %v", reply, err)
	}
	// The next order after every run delivered starts again with no gate.
	// Every run of the first goal is delivered, so the order starts a new goal.
	next := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order-3", IdempotencyKey: "GOAL-order-3"}
	third, err := r.ManualOrder(ctx, service, next, second.RunID, "RUN-order-3", ManualOrder{Title: "Write three", Instructions: "Create order-3.txt.", Files: []string{"order-3.txt"}})
	if err != nil || third.TaskID != "order-3" {
		t.Fatalf("order after delivery = %+v, %v", third, err)
	}
}

// A branch that changed the same file as an order since the order started
// stops the delivery with the reason, and changes nothing.
func TestManualMergeDeliveryStopsOnConflictingBranch(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualRunStage(ctx, service, first.RunID, row.Revision, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	root := r.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "order-1.txt"), []byte("the owner's own line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", "order-1.txt")
	marshalGit(t, root, "commit", "-m", "owner change")
	before := marshalGit(t, root, "rev-parse", "HEAD")
	row, err = r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.ManualRunStage(ctx, service, first.RunID, row.Revision, "merge", first.TaskID)
	// Since b40ea83b (v0.8.5) the next step reads ManualMergeAction ("merge it
	// to put it on your branch").
	if err != nil || !strings.Contains(reply, "changed the same files") || !strings.Contains(reply, ManualMergeAction) {
		t.Fatalf("merge onto a conflicting branch = %q, %v", reply, err)
	}
	if after := marshalGit(t, root, "rev-parse", "HEAD"); after != before {
		t.Fatalf("a stopped delivery moved the branch: %s -> %s", before, after)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "order-1.txt")); string(got) != "the owner's own line\n" {
		t.Fatalf("a stopped delivery changed the owner's file: %q", got)
	}
	// Once the owner takes his change back, merging the task again retries
	// the delivery.
	marshalGit(t, root, "reset", "--hard", "HEAD~1")
	row, err = r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	reply, err = r.ManualRunStage(ctx, service, first.RunID, row.Revision, "merge", first.TaskID)
	if err != nil || !(strings.Contains(reply, "is delivered") || manualDelivered(reply)) {
		t.Fatalf("merge again after the conflict = %q, %v", reply, err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "order-1.txt")); string(got) != "done\n" {
		t.Fatalf("the retried delivery is not on the branch: %q", got)
	}
}

// An order given without files may change any top-level file or folder the
// project tracks, never MARSHAL's own state; a plain-language order gets its
// missing parts filled, an empty one is refused.
func TestManualOrderPlainLanguageDefaults(t *testing.T) {
	_, r, _, _ := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", "CLAUDE.md")
	marshalGit(t, root, "commit", "-m", "instructions")
	files, err := manualOrderScope(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("empty default scope")
	}
	for _, f := range files {
		if strings.HasPrefix(f, ".marshal") || strings.Contains(f, "/") || marshal.ReservedPath(f) {
			t.Fatalf("default scope entry %q", f)
		}
	}
	plain := ManualOrder{Instructions: "Tidy the README.\nKeep the rest."}
	if err := plain.Validate(); err != nil {
		t.Fatalf("plain-language order refused: %v", err)
	}
	if filled := plain.WithDefaults(); filled.Title != "Tidy the README." || len(filled.Acceptance) != 1 || filled.Check != "" {
		t.Fatalf("defaults = %+v", filled)
	}
	if err := (ManualOrder{}).Validate(); err == nil {
		t.Fatal("an empty order was accepted")
	}
}

// A build or merge asked for while the same run is busy answers promptly.
// The owner can merge the tasks in any order, and delivery includes all of them.
func TestManualUnmergedOrderDoesNotBlockLaterOrders(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	release, holding := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	base := service.Drivers["codex"].(manualTestWorker).Governed
	held := base
	var once sync.Once
	held.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.Task.PlanTaskID == "order-1" {
			once.Do(func() { close(holding) })
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return base.Run(ctx, req)
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{held}}
	stage := func(runID, name, task string) (string, error) {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(ctx, service, runID, row.Revision, name, task)
	}
	built := make(chan error, 1)
	go func() {
		_, err := stage(first.RunID, "build", first.TaskID)
		built <- err
	}()
	waitForOrderWorker(t, holding, built)
	waitManualBuildSetup(t, service, first.RunID)
	// Asking again for order-1 while its worker runs answers promptly and
	// names the stop key.
	for _, name := range []string{"build", "merge"} {
		answered := make(chan string, 1)
		go func() {
			reply, err := stage(first.RunID, name, first.TaskID)
			answered <- fmt.Sprintf("%s|%v", reply, err)
		}()
		select {
		case got := <-answered:
			if !strings.Contains(got, "is being built by a worker now") || !strings.Contains(got, ManualStopKey) {
				t.Fatalf("%s while order-1 builds = %q", name, got)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s while order-1 builds did not answer", name)
		}
	}
	unblock()
	waitForOrderBuild(t, built)
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Instructions: "Create order-2.txt.", Files: []string{"order-2.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stage(second.RunID, "build.skip-tests", second.TaskID); err != nil {
		t.Fatal(err)
	}
	if reply, err := stage(second.RunID, "merge", second.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of order-2 past an unmerged order-1 = %q, %v", reply, err)
	}
	next := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order-3", IdempotencyKey: "GOAL-order-3"}
	third, err := r.ManualOrder(ctx, service, next, second.RunID, "RUN-order-3", ManualOrder{Instructions: "Create order-3.txt.", Files: []string{"order-3.txt"}})
	if err != nil {
		t.Fatalf("an order while order-1 is still open and unmerged = %v", err)
	}
	if _, err := stage(third.RunID, "build.skip-tests", third.TaskID); err != nil {
		t.Fatal(err)
	}
	if reply, err := stage(first.RunID, "merge", first.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("late merge of order-1 = %q, %v", reply, err)
	}
	if reply, err := stage(third.RunID, "merge", third.TaskID); err != nil || !manualDelivered(reply) {
		t.Fatalf("merge of order-3 = %q, %v", reply, err)
	}
	for _, name := range []string{"order-1.txt", "order-2.txt", "order-3.txt"} {
		if _, err := os.Stat(filepath.Join(r.ProjectRoot(), name)); err != nil {
			t.Fatalf("%s is not on the owner's branch: %v", name, err)
		}
	}
}

func TestStoppedManualMergeSettlesPublishedDelivery(t *testing.T) {
	for _, fault := range []string{"stop", "restart"} {
		t.Run(fault, func(t *testing.T) {
			manualReviewStub(t)
			ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
			stage := func(ctx context.Context, name string) error {
				row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
				if err != nil {
					t.Fatal(err)
				}
				_, err = r.ManualRunStage(ctx, service, order.RunID, row.Revision, name, order.TaskID)
				return err
			}
			if err := stage(ctx, "build"); err != nil {
				t.Fatal(err)
			}
			ownerFile := filepath.Join(r.ProjectRoot(), "owner-notes.txt")
			if err := os.WriteFile(ownerFile, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			const request = "published-merge"
			reached := false
			service.AfterLifecycleEffect = func(kind, _ string) error {
				if kind != "close" {
					return nil
				}
				reached = true
				if fault == "restart" {
					return fmt.Errorf("lost process after publication")
				}
				if stopped, err := r.StopManualAttempt(ctx, order.RunID, request); err != nil || !stopped {
					t.Fatalf("Stop after publication = %v, %v", stopped, err)
				}
				return nil
			}
			_ = stage(WithManualAttemptRequest(ctx, request), "merge")
			if !reached {
				t.Fatal("merge did not publish")
			}
			before, rev, err := service.load(ctx, order.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if fault == "restart" {
				if before.Operation == nil {
					t.Fatal("missing published close intent")
				}
				if _, _, err := service.recoverOperation(ctx, order.RunID, before, rev); err != nil {
					t.Fatal(err)
				}
			}
			after, err := service.Snapshot(ctx, order.RunID)
			if err != nil || after.State != marshal.Closed || after.Operation != nil {
				t.Fatalf("published run state = %s, retained operation = %v, err = %v", after.State, after.Operation != nil, err)
			}
			if data, err := os.ReadFile(ownerFile); err != nil || string(data) != "mine" {
				t.Fatalf("owner notes = %q, %v", data, err)
			}
		})
	}
}
