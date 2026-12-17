package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func manualOrderFor(id string) ManualOrder {
	return ManualOrder{Title: "Write " + id, Instructions: "Create " + id + ".txt with one line.\nKeep other files unchanged.",
		Acceptance: []string{id + ".txt exists"}, Files: []string{id + ".txt"}, Check: "test -f " + id + ".txt"}
}

// One owner order creates the goal, an approved one-task plan and a build.
// In the governed edition a second order joins the same run only once the
// first is reviewed and merged, and review, the final check and close stay
// owner commands.
func manualOrderRuntime(t *testing.T) (context.Context, *Runtime, *MarshalService) {
	t.Helper()
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/"+statepath.DirName+"/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", ".gitignore", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
	marshalGit(t, root, "commit", "-m", "Add fixture metadata")
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)

	fixture, _ := marshalFixture(t, 1)
	service := r.Marshal()
	strongFixtureProviders(t, r, service, "worker")
	service.Model = fixture.Model
	service.GateState = fixture.GateState
	service.Reviewer = fixture.Reviewer
	service.CrossReview = fixture.CrossReview
	service.Verify, service.VerifierProvider = fixture.Verify, fixture.VerifierProvider
	service.IndependentVerify = fixture.IndependentVerify
	if service.ModelProvider == "" {
		service.ModelProvider = fixture.ModelProvider
	}
	worker := fixture.Drivers["worker"].(driver.Governed)
	worker.Check = func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
		return fixtureCheckRunner(ctx, "", "", "", dir, command)
	}
	service.Drivers = map[string]driver.Driver{"worker": manualTestWorker{worker}}
	return ctx, r, service
}

func TestManualOrderStartsBuildAndFollowUpJoinsRun(t *testing.T) {
	ctx, r, service := manualOrderRuntime(t)
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "order"}

	// Auto mode refuses an order before it touches any state.
	if _, err := r.ManualOrder(ctx, service, envelope, "", "auto", manualOrderFor("order-1")); !errors.Is(err, marshal.ErrManualWorkModeUnavailable) {
		t.Fatalf("Auto order = %v", err)
	}
	if _, err := r.ManualGoal(ctx); !errors.Is(err, model.ErrGoalNotFound) {
		t.Fatalf("Auto order created a goal: %v", err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	// Without the local owner authority the order is refused.
	if _, err := r.ManualOrder(t.Context(), service, envelope, "", "stranger", manualOrderFor("order-1")); !errors.Is(err, model.ErrUnauthorized) {
		t.Fatalf("order without owner authority = %v", err)
	}
	incomplete := ManualOrder{Title: "x"}
	if marshal.ManualSafeguardsOptional {
		incomplete = ManualOrder{} // a plain-language order needs only what to do
	}
	if _, err := r.ManualOrder(ctx, service, envelope, "", "bad", incomplete); err == nil {
		t.Fatal("incomplete written order accepted")
	}
	if marshal.ManualSafeguardsOptional {
		// The default edition's orders run side by side, each in its own run:
		// TestManualOrdersRunSideBySideAndMergeDelivers covers them.
		return
	}

	stage := func(name, task string) error {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), "order")
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.ManualRunStage(ctx, service, "order", row.Revision, name, task)
		return err
	}
	requireStage := func(name, task string) {
		t.Helper()
		if err := stage(name, task); err != nil {
			t.Fatalf("%s %s: %v", name, task, err)
		}
	}
	taskState := func(id string) marshal.TaskState {
		t.Helper()
		run, err := service.Snapshot(ctx, "order")
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range run.Tasks {
			if task.PlanTaskID == id {
				return task.State
			}
		}
		t.Fatalf("task %s missing from %+v", id, run.Tasks)
		return ""
	}
	finish := func(id string) {
		t.Helper()
		if marshal.ManualSafeguardsOptional {
			requireStage("accept-unreviewed", id)
		} else {
			if err := stage("accept-unreviewed", id); err == nil || !strings.Contains(err.Error(), "review is required") {
				t.Fatalf("governed review was bypassed: %v", err)
			}
			requireStage("review", id)
		}
		requireStage("merge", id)
	}

	first, err := r.ManualOrder(ctx, service, envelope, "", "order", manualOrderFor("order-1"))
	if err != nil || first.RunID != "order" || first.TaskID != "order-1" || first.FollowUp {
		t.Fatalf("first order = %+v, %v", first, err)
	}
	goal, err := r.ManualGoal(ctx)
	if err != nil || goal.OriginalRequest != "Write order-1" {
		t.Fatalf("order goal = %+v, %v", goal, err)
	}
	if run, err := service.Snapshot(ctx, "order"); err != nil || run.State != marshal.Approved || len(run.Tasks) != 1 || run.Tasks[0].Mode != marshal.Native {
		t.Fatalf("order run = %+v, %v", run, err)
	}
	// The caller starts the build at once with the revision the order returned.
	if _, err := r.ManualRunStage(ctx, service, first.RunID, first.Revision, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	if got := taskState("order-1"); got != marshal.HandedIn {
		t.Fatalf("order build state = %s", got)
	}
	// A hand-in still waiting for the owner blocks the next order instead of
	// being reset by the plan change.
	if _, err := r.ManualOrder(ctx, service, envelope, "order", "unused", manualOrderFor("order-2")); err == nil || !strings.Contains(err.Error(), "before the next order") {
		t.Fatalf("order over a waiting hand-in = %v", err)
	}
	finish("order-1")

	second, err := r.ManualOrder(ctx, service, envelope, "order", "unused", manualOrderFor("order-2"))
	if err != nil || second.RunID != "order" || second.TaskID != "order-2" || !second.FollowUp {
		t.Fatalf("follow-up order = %+v, %v", second, err)
	}
	if again, err := r.ManualGoal(ctx); err != nil || again.ID != goal.ID {
		t.Fatalf("follow-up order changed the goal: %+v, %v", again, err)
	}
	if got := taskState("order-1"); got != marshal.Merged {
		t.Fatalf("follow-up order reset merged work: %s", got)
	}
	if _, err := r.ManualRunStage(ctx, service, second.RunID, second.Revision, "build", second.TaskID); err != nil {
		t.Fatal(err)
	}
	finish("order-2")
	if !marshal.ManualSafeguardsOptional {
		if err := stage("close", ""); err == nil || !strings.Contains(err.Error(), "/marshal check") {
			t.Fatalf("governed order delivered before the final check: %v", err)
		}
		requireStage("check", "")
	}
	requireStage("close", "")
	if run, err := service.Snapshot(ctx, "order"); err != nil || run.State != marshal.Closed {
		t.Fatalf("closed order run = %+v, %v", run, err)
	}
}

func TestManualInterruptedBuildWallBudget(t *testing.T) {
	for _, stopFirst := range []bool{false, true} {
		name := "timeout"
		if stopFirst {
			name = "stop then timeout"
		}
		t.Run(name, func(t *testing.T) {
			ctx, r, service := manualOrderRuntime(t)
			settings := marshal.DefaultSettings()
			settings.WorkMode = marshal.WorkModeManual
			settings.Budget.WallTime.Plan = 3
			if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
				t.Fatal(err)
			}
			envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-wall", IdempotencyKey: "wall"}
			order, err := r.ManualOrder(ctx, service, envelope, "", "wall", manualOrderFor("wall"))
			if err != nil {
				t.Fatal(err)
			}
			launched := make(chan struct{}, 3)
			service.Drivers["worker"] = manualTestWorker{driver.Governed{Provider: "test", Run: func(ctx context.Context, _ driver.Request) ([]marshal.CommandRecord, error) {
				launched <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}}}
			build := func(ctx context.Context) error {
				row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
				if err != nil {
					return err
				}
				_, err = r.ManualRunStage(ctx, service, order.RunID, row.Revision, "build", order.TaskID)
				return err
			}
			checkCharges := func(want int, min, max time.Duration) {
				t.Helper()
				history, err := r.Store().MarshalDecisions(ctx, order.RunID)
				if err != nil {
					t.Fatal(err)
				}
				count, total := 0, time.Duration(0)
				for _, e := range history {
					if wall := time.Duration(int64Number(e.Data["wall_ns"])); e.Type == events.EventTypeMarshalUsageCharged && wall > 0 {
						count++
						total += wall
						if e.TaskID != order.TaskID {
							t.Fatalf("wall charge attributed to task %q", e.TaskID)
						}
					}
				}
				if count != want || total < min || total >= max {
					t.Fatalf("wall charges = %d, total = %v; want %d in [%v, %v)", count, total, want, min, max)
				}
			}
			wantCharges := 1
			if stopFirst {
				stopped := WithManualAttemptRequest(ctx, "stop-build")
				stopped = WithManualBuildHooks(stopped, func() {
					time.Sleep(100 * time.Millisecond)
					if ok, err := r.StopManualAttempt(ctx, order.RunID, "stop-build"); err != nil || !ok {
						t.Errorf("stop build = %t, %v", ok, err)
					}
				}, nil)
				if err := build(stopped); !errors.Is(err, errManualAttemptStopped) {
					t.Fatalf("stopped build = %v", err)
				}
				checkCharges(1, 100*time.Millisecond, 3*time.Second)
				wantCharges++
			}
			if err := build(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("timed-out build = %v", err)
			}
			checkCharges(wantCharges, 3*time.Second, 4*time.Second)
			for range 2 {
				if err := build(ctx); err == nil || !strings.Contains(err.Error(), "plan wall time ceiling reached") {
					t.Fatalf("retry after spending the plan wall time = %v", err)
				}
			}
			if got := len(launched); got != wantCharges {
				t.Fatalf("worker launched %d times; want %d", got, wantCharges)
			}
			checkCharges(wantCharges, 3*time.Second, 4*time.Second)
		})
	}
}

func TestManualStopFinishesAfterWallChargeFails(t *testing.T) {
	ctx, r, service := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-charge", IdempotencyKey: "charge"}
	order, err := r.ManualOrder(ctx, service, envelope, "", "charge", manualOrderFor("charge"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", r.layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_interrupted_charge BEFORE INSERT ON structured_events
		WHEN NEW.event_type = 'marshal.usage.charged' AND json_extract(NEW.data_json, '$.charge_phase') = 'dispatch_interrupted'
		BEGIN SELECT RAISE(ABORT, 'interrupted charge failed'); END`); err != nil {
		t.Fatal(err)
	}
	service.Drivers["worker"] = manualTestWorker{driver.Governed{Provider: "test", Run: func(ctx context.Context, _ driver.Request) ([]marshal.CommandRecord, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}}
	const request = "stop-with-charge-failure"
	buildCtx := WithManualAttemptRequest(ctx, request)
	buildCtx = WithManualBuildHooks(buildCtx, func() {
		if stopped, err := r.StopManualAttempt(ctx, order.RunID, request); !stopped || err != nil {
			t.Errorf("Stop = %v, %v", stopped, err)
		}
	}, nil)
	_, err = r.ManualRunStage(buildCtx, service, order.RunID, order.Revision, "build", order.TaskID)
	if !errors.Is(err, errManualAttemptStopped) || !errors.Is(err, events.ErrEventStoreFailed) {
		t.Fatalf("build did not return both errors: %v", err)
	}
	run, err := service.Snapshot(ctx, order.RunID)
	if err != nil || run.Tasks[0].State != marshal.Queued || run.Operation != nil {
		t.Errorf("stopped task was not recovered: %+v, %v", run, err)
	}
	attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), order.RunID)
	if err != nil || len(attempts) != 1 || attempts[0].Outcome != "stopped by owner" || attempts[0].Finished.IsZero() {
		t.Errorf("stopped attempt was not finished: %+v, %v", attempts, err)
	}
}

func TestManualBuildWallBudgetIncludesDispatchPreparation(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		name := "hand-in"
		if timeout {
			name = "timeout before launch"
		}
		t.Run(name, func(t *testing.T) {
			ctx, r, service := manualOrderRuntime(t)
			settings := marshal.DefaultSettings()
			settings.WorkMode = marshal.WorkModeManual
			settings.Budget.WallTime.Task = 4
			if timeout {
				settings.Budget.WallTime.Task = 1
			}
			if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
				t.Fatal(err)
			}
			envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-prepare", IdempotencyKey: "prepare"}
			order, err := r.ManualOrder(ctx, service, envelope, "", "prepare", manualOrderFor("prepare"))
			if err != nil {
				t.Fatal(err)
			}
			delay := 150 * time.Millisecond
			if timeout {
				delay = 2 * time.Second
			}
			missingDeadline := errors.New("dispatch preparation had no wall deadline")
			var prepElapsed time.Duration
			var prepDeadline time.Time
			service.ProjectContext = func(ctx context.Context, _, _ string) (string, error) {
				start := time.Now()
				prepDeadline, _ = ctx.Deadline()
				defer func() { prepElapsed = time.Since(start) }()
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-timer.C:
					if timeout {
						return "", missingDeadline
					}
					return "", nil
				}
			}
			if !timeout {
				service.Drivers["worker"] = manualTestWorker{driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
					if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(prepDeadline) {
						t.Errorf("worker deadline %v differs from preparation deadline %v", deadline, prepDeadline)
					}
					return nil, os.WriteFile(filepath.Join(req.Worktree, "prepare.txt"), []byte("done\n"), 0o600)
				}, Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
					return fixtureCheckRunner(ctx, "", "", "", dir, command)
				}}}
			}
			ctx = WithManualBuildHooks(ctx, func() {
				if timeout {
					t.Error("worker launched after timing out during preparation")
				}
			}, nil)
			_, err = r.ManualRunStage(ctx, service, order.RunID, order.Revision, "build", order.TaskID)
			if timeout && !errors.Is(err, context.DeadlineExceeded) || !timeout && err != nil {
				t.Fatalf("build = %v", err)
			}
			history, err := r.Store().MarshalDecisions(ctx, order.RunID)
			if err != nil {
				t.Fatal(err)
			}
			var elapsed []time.Duration
			for _, event := range history {
				if wall := time.Duration(int64Number(event.Data["wall_ns"])); event.Type == events.EventTypeMarshalUsageCharged && wall > 0 {
					elapsed = append(elapsed, wall)
				}
			}
			if len(elapsed) != 1 || elapsed[0] < prepElapsed {
				t.Fatalf("wall charges = %v, preparation took %v", elapsed, prepElapsed)
			}
			want := marshal.HandedIn
			if timeout {
				want = marshal.Queued
				if elapsed[0] < time.Second {
					t.Errorf("pre-launch timeout charged %v, want at least 1s", elapsed[0])
				}
			}
			run, err := service.Snapshot(ctx, order.RunID)
			if err != nil || run.Operation != nil || run.Tasks[0].State != want {
				t.Fatalf("build did not settle as %s: %+v, %v", want, run, err)
			}
		})
	}
}

func TestManualOrdersKeepOneRunAndPreserveHandIn(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("the governed edition requires review before adding another order")
	}
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	env := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-two", IdempotencyKey: "two"}
	first, err := r.ManualOrder(ctx, s, env, "", "first", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualRunStage(ctx, s, first.RunID, first.Revision, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	second, err := r.ManualOrder(ctx, s, env, "", "second", manualOrderFor("order-2"))
	if err != nil || second.RunID != first.RunID || !second.FollowUp {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	run, err := s.Snapshot(ctx, first.RunID)
	if err != nil || len(run.Tasks) != 2 || run.Tasks[0].State != marshal.HandedIn || run.Tasks[0].ResultCommit == "" {
		t.Fatalf("saved run = %+v, %v", run, err)
	}
}

func TestManualOwnerCanReturnAcceptedTask(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	env := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-return", IdempotencyKey: "return"}
	order, err := r.ManualOrder(ctx, s, env, "", "return", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	reviewStep := "review"
	if marshal.ManualSafeguardsOptional {
		reviewStep = "accept-unreviewed"
	}
	for _, step := range []string{"build", reviewStep} {
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ManualRunStage(ctx, s, order.RunID, row.Revision, step, order.TaskID); err != nil {
			t.Fatal(err)
		}
	}
	s.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	if _, err := s.ReturnByUser(ctx, order.RunID, order.TaskID, "lowercase the rest"); err != nil {
		t.Fatal(err)
	}
	run, err := s.Snapshot(ctx, order.RunID)
	if err != nil || run.Tasks[0].State != marshal.Returned {
		t.Fatalf("returned run = %+v, %v", run, err)
	}
}

type manualReworkReviewer struct {
	MarshalModel
	prompt string
}

func (m *manualReworkReviewer) Review(_ context.Context, task marshal.Task, handIn marshal.HandIn, control marshal.Control) (marshal.Review, error) {
	m.prompt = (&MarshalCLI{}).marshalReviewPrompt(task, handIn, control)
	return marshal.Review{Verdict: marshal.VerdictAccept}, nil
}

func TestManualOwnerReturnRequirementsReachReviewer(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	env := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-required", IdempotencyKey: "required"}
	order, err := r.ManualOrder(ctx, s, env, "", "required", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	stage := func(step string) {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ManualRunStage(ctx, s, order.RunID, row.Revision, step, order.TaskID); err != nil {
			t.Fatal(err)
		}
	}
	stage("build")
	s.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	const requirement = "lowercase the rest"
	if _, err := s.ReturnByUser(ctx, order.RunID, order.TaskID, requirement); err != nil {
		t.Fatal(err)
	}
	run, err := s.Snapshot(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	bc, err := s.briefContextFromTask(ctx, order.RunID, run, run.Tasks[0], true)
	if err != nil {
		t.Fatal(err)
	}
	if brief := MarshalTaskBrief(run.Tasks[0], bc); !strings.Contains(brief, "Owner's rework requirements") || !strings.Contains(brief, requirement) {
		t.Error("worker has no binding owner rework requirement")
	}
	stage("build")
	reviewer := &manualReworkReviewer{MarshalModel: s.Model}
	s.Model = reviewer
	stage("review")
	if !strings.Contains(reviewer.prompt, requirement) || !strings.Contains(reviewer.prompt, "Check each owner rework requirement") {
		t.Fatal("reviewer did not receive the owner's rework requirement")
	}
}

func TestManualOrderRefusesCrossBranchAppend(t *testing.T) {
	ctx, r, service := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-bound", IdempotencyKey: "branch-order"}
	first, err := r.ManualOrder(ctx, service, envelope, "", "RUN-bound", manualOrderFor("first"))
	if err != nil {
		t.Fatal(err)
	}
	root := r.ProjectRoot()
	bound := marshalGit(t, root, "symbolic-ref", "--short", "HEAD")
	marshalGit(t, root, "checkout", "-b", "feature")
	before, err := service.Store.GetMarshalRun(ctx, service.ProjectID, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	order := manualOrderFor("another")
	_, err = r.ManualOrder(ctx, service, CommandEnvelope{}, "", "RUN-other", order)
	if err == nil || !strings.Contains(err.Error(), bound) || !strings.Contains(err.Error(), "Switch") {
		t.Fatalf("cross-branch order = %v", err)
	}
	after, err := service.Store.GetMarshalRun(ctx, service.ProjectID, first.RunID)
	if err != nil || after.Revision != before.Revision {
		t.Fatalf("refusal changed run revision from %d to %d: %v", before.Revision, after.Revision, err)
	}
	marshalGit(t, root, "checkout", bound)
	if result, err := r.ManualOrder(ctx, service, CommandEnvelope{}, "", "RUN-other", order); err != nil || !result.FollowUp {
		t.Fatalf("same branch order = %+v, %v", result, err)
	}
}
