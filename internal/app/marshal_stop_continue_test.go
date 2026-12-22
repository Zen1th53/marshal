package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// stopContinueRun drives one Auto goal of two tasks through the canonical
// engine. The worker of task convert blocks in its turn until the owner's
// Stop interrupts it, as often as blocked says, and then finishes the task.
type stopContinueRun struct {
	t       *testing.T
	base    context.Context // without an owner; restart adds the new one
	ctx     context.Context
	s       *MarshalService
	runtime *Runtime
	fixture *MarshalService
	id      string
	midTurn chan string
	blocked atomic.Int32
	turns   sync.Map
	mu      sync.Mutex
	held    bool
	changed chan struct{}
	cancel  context.CancelFunc
	done    chan stopContinueResult
}

type stopContinueResult struct {
	run marshal.Run
	err error
}

func newStopContinueRun(t *testing.T, stops int) *stopContinueRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	fixture, _ := marshalUserCloseFixture(t, 1)
	runtime := requiredProcess05TestRuntime(t, fixture)
	base := ctx
	ctx = requiredTestOwnerContext(t, runtime, ctx)
	projectRecord, err := runtime.Store().Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	projectID := requiredProcess05TestProjectID(runtime, projectRecord.ID)
	goal := planGoal()
	goal.ID, goal.SessionID, goal.ProjectID = "GOAL-stop-continue", "SESSION-stop-continue", projectID
	goal.SuccessCriteria = []string{"convert.txt exists", "tests.txt exists"}
	if err = runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	request := requiredProcess05PlanRequest(planCreateRequest())
	if isExtremeBuild {
		request.Mode = plan.ModeUltra
	}
	request.SessionID, request.ProjectID = goal.SessionID, projectid.ID(projectID)
	request.Tasks = []plan.Task{
		{ID: "convert", Title: "convert the notes", Mutating: true, Weight: 1, Paths: []string{"convert.txt"}, Criteria: []string{"convert.txt exists"}, Instructions: "Write convert.txt"},
		{ID: "tests", Title: "add the tests", Mutating: true, Weight: 1, Paths: []string{"tests.txt"}, Criteria: []string{"tests.txt exists"}, Instructions: "Write tests.txt"},
	}
	p, err := runtime.Plans().Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{"convert": {"test -f convert.txt"}, "tests": {"test -f tests.txt"}}
	if err = runtime.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Plans().Approve(ctx, projectid.ID(projectID)); err != nil {
		t.Fatal(err)
	}
	r := &stopContinueRun{t: t, base: base, ctx: ctx, fixture: fixture, id: "RUN-stop-continue", midTurn: make(chan string, 1), changed: make(chan struct{})}
	r.blocked.Store(int32(stops))
	r.wire(runtime)
	if _, err = r.s.BindApprovedPlan(ctx, r.id); err != nil {
		t.Fatal(err)
	}
	return r
}

// wire connects the run's workers and reviewers to an open runtime.
func (r *stopContinueRun) wire(runtime *Runtime) {
	t, fixture := r.t, r.fixture
	t.Helper()
	r.runtime = runtime
	requiredRegisterProcess05TestHarness(t, runtime, "codex", func(turn context.Context, task execution.TaskExecution, _ execution.ConstraintPackage, worktree string) (execution.TaskResult, error) {
		count, _ := r.turns.LoadOrStore(task.TaskID, new(atomic.Int32))
		count.(*atomic.Int32).Add(1)
		trap, err := runtime.armHoneypot(worktree)
		if err != nil {
			return execution.TaskResult{}, err
		}
		t.Cleanup(func() { _ = trap.Close() })
		if task.TaskID == "convert" && r.blocked.Add(-1) >= 0 {
			// The worker has half-written work when the owner stops it.
			if err := os.WriteFile(filepath.Join(worktree, "convert.txt"), []byte("half\n"), 0600); err != nil {
				return execution.TaskResult{}, err
			}
			r.midTurn <- worktree
			<-turn.Done()
			return execution.TaskResult{TaskID: task.TaskID}, turn.Err()
		}
		if err := os.WriteFile(filepath.Join(worktree, task.TaskID+".txt"), []byte("done\n"), 0600); err != nil {
			return execution.TaskResult{}, err
		}
		return execution.TaskResult{TaskID: task.TaskID, Success: true}, nil
	})
	s, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	s.GateState = fixture.GateState
	s.ModelProvider = "review-test"
	s.Model = marshalFakeModel{review: marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "marshal"}}
	s.GovernedCheck = fixtureCheckRunner
	s.InstalledVersion = installedCLIVersion
	strongFixtureProviders(t, runtime, s, "codex")
	s.GovernedDrivers = map[string]driver.Driver{"codex": driver.Governed{Provider: "codex", Run: runtime.marshalProcess05Run(s)}}
	s.CrossReview = func(_ context.Context, task marshal.Task, _ marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "second", EvidenceRefs: []string{"check:" + task.Checks[0].Command}}, "review-test", nil
	}
	s.Verify, s.IndependentVerify = fixture.Verify, fixture.IndependentVerify
	s.VerifierProvider = fixtureVerifierProvider(runtime, "verifier-test")
	// The terminal's hold: while the run is stopped nothing new launches.
	s.HeldTask = func(string, string) bool { r.mu.Lock(); defer r.mu.Unlock(); return r.held }
	s.HoldChanged = func() <-chan struct{} { r.mu.Lock(); defer r.mu.Unlock(); return r.changed }
	r.s = s
}

// restart closes Marshal and opens the project again.
func (r *stopContinueRun) restart() {
	r.t.Helper()
	runtime := reopenProcess05TestRuntime(r.t, r.runtime)
	r.ctx = requiredTestOwnerContext(r.t, runtime, r.base)
	r.wire(runtime)
}

// stopRun is the owner's whole Stop as the Board sends it: the execution is
// interrupted and the run itself gets the stop command, which fences it and
// leaves it waiting for the owner.
func (r *stopContinueRun) stopRun() {
	r.t.Helper()
	r.hold(true)
	r.interrupt()
	if isExtremeBuild {
		envelope := CommandEnvelope{ProjectID: r.runtime.ProjectIdentity(), SessionID: r.id, IdempotencyKey: "stop-command"}
		if _, err := r.s.CommandRun(r.ctx, envelope, RunCommandInput{Operation: "stop"}); err != nil {
			r.t.Fatal(err)
		}
	}
	r.endExecution()
	if !isExtremeBuild {
		// This edition's fixture has no local operator to send the command;
		// this is what the command saves.
		run, rev, err := r.s.load(r.ctx, r.id)
		if err != nil {
			r.t.Fatal(err)
		}
		run.CommandFence = "stop"
		pauseMarshal(&run, marshal.Pause{Reason: "operator requested stop", ResumeState: run.State, Code: marshal.CodeOperatorIntervention, Action: marshal.PauseResume, Resolutions: []string{"resume after inspecting the run"}})
		if err = r.s.save(r.ctx, r.id, run, rev); err != nil {
			r.t.Fatal(err)
		}
	}
	// The collector may end before it carried the command out. The fence is
	// saved then, and the command is carried out as the run continues.
	run, _, err := r.s.load(r.ctx, r.id)
	if err != nil || run.CommandFence != "stop" || run.State == marshal.AwaitingUser && (run.Pause == nil || run.Pause.Reason != "operator requested stop") {
		r.t.Fatalf("the stopped run is %s, fence %q, pause %+v: %v", run.State, run.CommandFence, run.Pause, err)
	}
}

func (r *stopContinueRun) hold(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held = on
	close(r.changed)
	r.changed = make(chan struct{})
}

// start executes the run in the background, granting each task approval.
func (r *stopContinueRun) start() {
	ctx, cancel := context.WithCancel(r.ctx)
	r.cancel, r.done = cancel, make(chan stopContinueResult, 1)
	done := r.done
	go func() {
		run, err := r.execute(ctx)
		done <- stopContinueResult{run, err}
	}()
}

func (r *stopContinueRun) execute(ctx context.Context) (marshal.Run, error) {
	for {
		run, err := executeUntilOwnerCard(ctx, r.s, r.id, func(marshal.Task, BriefContext) string { return "do the approved task" })
		// The governed edition returns the wait for a task's approval as an
		// error, the default edition as a pause.
		approval := err != nil && strings.Contains(err.Error(), "use /approve") ||
			err == nil && run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeApprovalWait
		if !approval || ctx.Err() != nil {
			return run, err
		}
		if err = r.approve(ctx); err != nil {
			return run, err
		}
		if _, err = r.s.Resume(ctx, r.id); err != nil {
			return run, err
		}
	}
}

// approve grants every waiting task approval, as the Marshal does by itself.
func (r *stopContinueRun) approve(ctx context.Context) error {
	service := r.runtime.Execution()
	runs, err := service.ListRuns(ctx)
	if err != nil {
		return err
	}
	for _, part := range runs {
		for _, task := range part.Tasks {
			if task.State != execution.TaskNeedsApproval {
				continue
			}
			if err = service.Approve(ctx, task.ApprovalID, "operator", "approve the exact task"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *stopContinueRun) waitMidTurn() string {
	r.t.Helper()
	select {
	case worktree := <-r.midTurn:
		return worktree
	case got := <-r.done:
		r.t.Fatalf("the run ended before convert's worker started: %s %+v %v", got.run.State, got.run.Pause, got.err)
	case <-time.After(30 * time.Second):
		r.t.Fatal("convert's worker did not start")
	}
	return ""
}

// parts is the run's canonical execution: its root and, by task, its lanes.
func (r *stopContinueRun) parts() (execution.ExecutionRun, map[string]execution.ExecutionRun) {
	r.t.Helper()
	run, _, err := r.s.load(r.ctx, r.id)
	if err != nil {
		r.t.Fatal(err)
	}
	parts, err := r.runtime.process05Runs(r.ctx, run)
	if err != nil || len(parts) == 0 {
		r.t.Fatalf("no canonical execution: %v", err)
	}
	lanes := map[string]execution.ExecutionRun{}
	for _, lane := range parts[1:] {
		lanes[lane.LaneTaskID] = lane
	}
	return parts[0], lanes
}

func (r *stopContinueRun) task(id string) marshal.Task {
	r.t.Helper()
	run, _, err := r.s.load(r.ctx, r.id)
	if err != nil {
		r.t.Fatal(err)
	}
	return run.Tasks[taskIndex(run, id)]
}

func (r *stopContinueRun) wait(what string, ok func() bool) {
	r.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out: %s%s", what, r.attempts())
		}
	}
}

// stop is the owner's Stop: the execution is interrupted, which fences new
// work and ends the worker's turn. collected leaves the run's collector alive
// so that it records the stop; otherwise it is cancelled right after the
// interrupt, and usually the stop stays unrecorded until Continue.
func (r *stopContinueRun) stop(collected bool) {
	r.t.Helper()
	r.hold(true)
	r.interrupt() // before the collector ends, as the Board does it
	if collected {
		r.wait("the stopped task was not collected", func() bool { return r.task("convert").State == marshal.Queued })
	}
	r.endExecution()
}

// interrupt stops the running execution at its root.
func (r *stopContinueRun) interrupt() {
	r.t.Helper()
	root, _ := r.parts()
	engine := r.runtime.Execution().Engine()
	r.wait("Stop was not recorded", func() bool {
		root, _ = r.parts()
		_, err := engine.ControlRun(r.ctx, root.RunID, "interrupt", root.Version)
		if err != nil && !errors.Is(err, execution.ErrRunConflict) {
			r.t.Fatal(err)
		}
		return err == nil
	})
}

// endExecution ends the run's collector and waits for its workers to end.
func (r *stopContinueRun) endExecution() {
	r.t.Helper()
	r.cancel()
	root, _ := r.parts()
	engine := r.runtime.Execution().Engine()
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		r.t.Fatal("the run did not stop")
	}
	r.wait("the worker did not stop", func() bool { return !engine.IsExecuting(root.RunID) })
}

// resumeParts resumes each part of the execution Stop left paused, as
// Continue does.
func (r *stopContinueRun) resumeParts() {
	r.t.Helper()
	root, lanes := r.parts()
	engine := r.runtime.Execution().Engine()
	for _, part := range append([]execution.ExecutionRun{root}, mapValues(lanes)...) {
		if !part.StoppedByOperator || part.State != execution.RunPaused {
			continue
		}
		if _, err := engine.ControlRun(r.ctx, part.RunID, "resume", part.Version); err != nil {
			r.t.Fatalf("resume %s: %v", part.RunID, err)
		}
	}
	r.hold(false)
}

func mapValues(m map[string]execution.ExecutionRun) []execution.ExecutionRun {
	out := make([]execution.ExecutionRun, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// carryOn is the owner's Continue after resumeParts.
func (r *stopContinueRun) carryOn() {
	r.t.Helper()
	run, err := r.s.Resume(r.ctx, r.id)
	if err == nil && run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeApprovalWait {
		// The stop caught the tasks waiting for their approvals.
		if err = r.approve(r.ctx); err == nil {
			run, err = r.s.Resume(r.ctx, r.id)
		}
	}
	if err != nil || run.State == marshal.AwaitingUser {
		r.t.Fatalf("Continue did not resume the run: %s %+v %v", run.State, run.Pause, err)
	}
	r.start()
}

// finish waits for the run to reach its delivery with both tasks merged and
// nothing counted against the stopped one.
func (r *stopContinueRun) finish() marshal.Run {
	r.t.Helper()
	var got stopContinueResult
	select {
	case got = <-r.done:
	case <-time.After(90 * time.Second):
		r.t.Fatal("the continued run did not finish")
	}
	if got.err != nil || got.run.State != marshal.Verifying && got.run.State != marshal.Closed || got.run.Pause != nil {
		r.t.Fatalf("the continued run ended %s %+v: %v%s", got.run.State, got.run.Pause, got.err, r.attempts())
	}
	for _, task := range got.run.Tasks {
		if task.State != marshal.Merged || len(task.ReturnsByAgent) != 0 {
			r.t.Fatalf("task %s ended %s (returns %v)", task.PlanTaskID, task.State, task.ReturnsByAgent)
		}
	}
	return got.run
}

// attempts describes every recorded execution attempt, for a failure.
func (r *stopContinueRun) attempts() string {
	runs, err := r.runtime.Execution().ListRuns(r.ctx)
	if err != nil {
		return "\n" + err.Error()
	}
	var out strings.Builder
	for _, run := range runs {
		fmt.Fprintf(&out, "\n%s lane of %q %s stopped=%t", run.RunID, run.LaneTaskID, run.State, run.StoppedByOperator)
		for id, task := range run.Tasks {
			fmt.Fprintf(&out, " [%s %s attempts=%d interrupted=%d %s]", id, task.State, task.Attempts, task.InterruptedAttempt, task.LastFailureReason)
		}
	}
	return out.String()
}

func (r *stopContinueRun) turnsOf(task string) int32 {
	count, ok := r.turns.Load(task)
	if !ok {
		return 0
	}
	return count.(*atomic.Int32).Load()
}

// The owner stops the run while a worker builds and then continues: the
// stopped task starts again and the goal is finished, however often he does
// it. A stop is his own order, so it uses up no retry of the task, and the
// stopped worker's half-written work stays where it was.
func TestStopDuringBuildThenContinueFinishesTheRun(t *testing.T) {
	// More stops than any automatic retry limit allows.
	const stops = 8
	r := newStopContinueRun(t, stops)
	r.start()
	kept := map[string]bool{}
	uncollected := 0
	for i := range stops {
		worktree := r.waitMidTurn()
		if i == 0 && isExtremeBuild {
			// Its sibling is finished: Continue merges it and the base moves on.
			r.wait("tests was not accepted", func() bool { s := r.task("tests").State; return s == marshal.Accepted || s == marshal.Merged })
		}
		r.stop(false)
		switch state := r.task("convert").State; state {
		case marshal.Dispatched:
			uncollected++
			kept[worktree] = true
		case marshal.Queued:
			// Recorded in time: the same attempt goes on in its worktree.
		default:
			t.Fatalf("stop %d left convert %s", i+1, state)
		}
		r.resumeParts()
		r.carryOn()
	}
	r.finish()
	if turns := r.turnsOf("convert"); turns != stops+1 {
		t.Fatalf("convert ran %d turns, want %d", turns, stops+1)
	}
	if convert := r.task("convert"); convert.AutomaticFreshRetries != 0 || infraRetryRounds(marshal.Run{Tasks: []marshal.Task{convert}}) != 0 {
		t.Fatalf("the owner's stops used up automatic retries: %+v", convert)
	}
	for worktree := range kept {
		if !isExtremeBuild {
			break // a serial run builds on in the task's one worktree
		}
		if body, err := os.ReadFile(filepath.Join(worktree, "convert.txt")); err != nil || string(body) != "half\n" {
			t.Fatalf("the stopped work in %s is gone: %q %v", worktree, body, err)
		}
	}
	decisions, err := r.s.Store.MarshalDecisions(r.ctx, r.id)
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	for _, ev := range decisions {
		summary, _ := ev.Data["summary"].(string)
		if strings.Contains(summary, "when Marshal stopped") {
			t.Fatalf("the owner's stop reads as Marshal stopping: %q", summary)
		}
		if ev.Type == events.EventTypeMarshalTaskReturned && ev.Data["counted"] == false && strings.Contains(summary, "You stopped this task's worker") {
			said++
		}
	}
	if said != uncollected {
		t.Fatalf("%d of %d continued stops are recorded", said, uncollected)
	}
}

// The run's collector can also record the stop itself before Continue: the
// task then waits in its queue and continues just the same.
func TestStopCollectedBeforeContinueFinishesTheRun(t *testing.T) {
	r := newStopContinueRun(t, 1)
	r.start()
	r.waitMidTurn()
	r.stop(true)
	r.resumeParts()
	r.carryOn()
	r.finish()
	if turns := r.turnsOf("convert"); turns != 2 {
		t.Fatalf("convert ran %d turns, want 2", turns)
	}
}

// A run that an older version left stuck works again: its stopped attempt was
// made ready by Continue, the next one was refused, and the task was parked
// with its automatic retries used up. The owner's retry starts it again,
// whether or not the root execution is still running.
func TestRetryStartsATaskAnOlderContinueLeftStuck(t *testing.T) {
	if !isExtremeBuild {
		t.Skip("only parallel task lanes were left this way")
	}
	for _, c := range []struct {
		name        string
		rootStopped bool
	}{{"root running", false}, {"root stopped again", true}} {
		t.Run(c.name, func(t *testing.T) { retryStuckTask(t, c.rootStopped) })
	}
}

func retryStuckTask(t *testing.T, rootStopped bool) {
	r := newStopContinueRun(t, 1)
	r.start()
	r.waitMidTurn()
	r.stop(false)
	r.resumeParts()
	if rootStopped {
		r.interrupt()
	}
	run, rev, err := r.s.load(r.ctx, r.id)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, "convert")
	run.Operation = nil
	retireInterruptedLane(&run.Tasks[i])
	run.Tasks[i].AutomaticFreshRetries = 2
	run.Tasks[i].LaunchKey = ""
	run.Tasks[i].State = marshal.Escalated
	run.Tasks[i].EscalationReason = laneAdmissionEscalation + ": previous task lane attempt is READY"
	run.State = marshal.Dispatching
	if err = r.s.save(r.ctx, r.id, run, rev); err != nil {
		t.Fatal(err)
	}
	if err = r.s.RetryTask(r.ctx, r.id, "convert", true); err != nil {
		t.Fatal(err)
	}
	r.resumeParts()
	r.carryOn()
	r.finish()
}

// Stop can land while the tasks are only being started: before a task's lane
// opened, while it is prepared, or as its worker begins. Continue finishes the
// run all the same, and no automatic retry is used up.
func TestStopWhileTasksStartThenContinueFinishesTheRun(t *testing.T) {
	for _, delay := range []time.Duration{0, 15 * time.Millisecond, 60 * time.Millisecond, 150 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			r := newStopContinueRun(t, 1)
			r.start()
			r.wait("the execution did not start", func() bool {
				run, _, err := r.s.load(r.ctx, r.id)
				if err != nil {
					t.Fatal(err)
				}
				parts, err := r.runtime.process05Runs(r.ctx, run)
				return err == nil && len(parts) > 0 && parts[0].State == execution.RunRunning
			})
			time.Sleep(delay)
			r.stop(false)
			r.blocked.Store(0)
			r.resumeParts()
			r.carryOn()
			r.finish()
			r.noRetryUsed()
		})
	}
}

// An attempt that was handed out but has no lane yet is still the next one to
// open: Continue does not number past it.
func TestContinueOpensTheLaneAStopPrevented(t *testing.T) {
	if !isExtremeBuild {
		t.Skip("only parallel plans open task lanes")
	}
	r := newStopContinueRun(t, 1)
	r.start()
	r.waitMidTurn()
	r.stop(false)
	run, rev, err := r.s.load(r.ctx, r.id)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, "convert")
	retireInterruptedLane(&run.Tasks[i])
	run.Tasks[i].State = marshal.Dispatched
	next := taskReturns(run.Tasks[i])
	if err = r.s.save(r.ctx, r.id, run, rev); err != nil {
		t.Fatal(err)
	}
	r.resumeParts()
	r.carryOn()
	r.finish()
	r.noRetryUsed()
	if got := taskReturns(r.task("convert")); got != next {
		t.Fatalf("convert finished in attempt %d, want %d", got+1, next+1)
	}
}

func (r *stopContinueRun) noRetryUsed() {
	r.t.Helper()
	for _, id := range []string{"convert", "tests"} {
		if task := r.task(id); task.AutomaticFreshRetries != 0 {
			r.t.Fatalf("the stop used up %d automatic retries of %s%s", task.AutomaticFreshRetries, id, r.attempts())
		}
	}
}

// Closing a stopped run never names a branch that does not exist, and says
// where the stopped worker's files are.
func TestCloseAfterStopNamesOnlyWorkThatExists(t *testing.T) {
	r := newStopContinueRun(t, 1)
	r.start()
	kept := r.waitMidTurn()
	if isExtremeBuild {
		r.wait("tests was not accepted", func() bool { s := r.task("tests").State; return s == marshal.Accepted || s == marshal.Merged })
	}
	r.stop(false)
	closed, err := r.s.CloseUndeliveredDetail(r.ctx, r.id)
	if err != nil {
		t.Fatal(err)
	}
	if closed.Integration != "" {
		if _, err := gitMarshal(r.ctx, r.s.Repository, "rev-parse", "--verify", "refs/heads/"+closed.Integration); err != nil {
			t.Fatalf("the close names %s, which does not exist", closed.Integration)
		}
	}
	decisions, err := r.s.Store.MarshalDecisions(r.ctx, r.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range decisions {
		if ev.Data["reason"] != OwnerClosedReason {
			continue
		}
		summary, _ := ev.Data["summary"].(string)
		if !strings.Contains(summary, filepath.Base(kept)) {
			t.Fatalf("the close does not say where the stopped work is (%s): %q", filepath.Base(kept), summary)
		}
		if branch, _ := ev.Data["integration_branch"].(string); branch != closed.Integration {
			t.Fatalf("the record names %q, the close %q", branch, closed.Integration)
		}
		return
	}
	t.Fatal("the close is not recorded")
}

// The owner's whole Stop leaves the run waiting for him. Continue finishes it,
// in the same session and after Marshal was closed and opened again.
func TestContinueAfterTheStopCommandFinishesTheRun(t *testing.T) {
	for _, c := range []struct {
		name    string
		restart bool
	}{{"same session", false}, {"after a restart", true}} {
		t.Run(c.name, func(t *testing.T) {
			r := newStopContinueRun(t, 1)
			r.start()
			kept := r.waitMidTurn()
			r.stopRun()
			if c.restart {
				r.restart()
			}
			r.resumeParts()
			r.carryOn()
			r.finish()
			if turns := r.turnsOf("convert"); turns != 2 {
				t.Fatalf("convert ran %d turns, want 2", turns)
			}
			// A serial run builds on in the task's one worktree.
			if body, err := os.ReadFile(filepath.Join(kept, "convert.txt")); isExtremeBuild && err != nil || isExtremeBuild && string(body) != "half\n" {
				t.Fatalf("the stopped work is gone: %q %v", body, err)
			}
		})
	}
}
