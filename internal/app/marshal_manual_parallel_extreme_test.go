//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// manualParallelStep bounds one step that must answer while a build is held.
const manualParallelStep = 30 * time.Second

// heldManualBuilds makes the fixture's worker wait, per task, until the test
// releases it. entered reports the worktree of each build as it starts.
type heldManualBuilds struct {
	mu      sync.Mutex
	entered chan driver.Request
	release map[string]chan struct{}
}

func holdManualBuilds(service *MarshalService, tasks ...string) *heldManualBuilds {
	h := &heldManualBuilds{entered: make(chan driver.Request, 8), release: map[string]chan struct{}{}}
	for _, task := range tasks {
		h.release[task] = make(chan struct{})
	}
	base := service.Drivers["codex"].(manualTestWorker).Governed
	held := base
	held.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		h.mu.Lock()
		gate := h.release[req.Task.PlanTaskID]
		h.mu.Unlock()
		if gate != nil {
			h.entered <- req
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return base.Run(ctx, req)
	}
	claude := held
	claude.Provider = "claude"
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{held}, "claude": manualTestWorker{claude}}
	return h
}

func (h *heldManualBuilds) free(task string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if gate := h.release[task]; gate != nil {
		close(gate)
		delete(h.release, task)
	}
}

func (h *heldManualBuilds) waitEntered(t *testing.T, what string) driver.Request {
	t.Helper()
	select {
	case req := <-h.entered:
		return req
	case <-time.After(manualParallelStep):
		t.Fatalf("%s: its worker did not start", what)
		return driver.Request{}
	}
}

type manualParallelRun struct {
	t       *testing.T
	ctx     context.Context
	r       *Runtime
	service *MarshalService
	runID   string
}

// manualParallelFixture is one Manual run with two independent queued tasks.
func manualParallelFixture(t *testing.T) (manualParallelRun, string, string) {
	t.Helper()
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Instructions: "Create order-2.txt.", Files: []string{"order-2.txt"}})
	if err != nil || second.RunID != first.RunID {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	return manualParallelRun{t, ctx, r, service, first.RunID}, first.TaskID, second.TaskID
}

func (m manualParallelRun) stage(name, task string) (string, error) {
	row, err := m.r.Store().GetMarshalRun(m.ctx, m.r.ProjectID(), m.runID)
	if err != nil {
		return "", err
	}
	// As a client does: the order names the task as it was shown.
	ctx := m.ctx
	if i := taskIndex(row.Value, task); i >= 0 && name != "review" {
		ctx = WithManualTaskTarget(ctx, TaskCommandDigest(row.Value.Tasks[i]))
	}
	return m.r.ManualRunStage(ctx, m.service, m.runID, row.Revision, name, task)
}

// start runs a stage in the background and returns where its answer lands.
func (m manualParallelRun) start(name, task string) <-chan string {
	out := make(chan string, 1)
	go func() {
		reply, err := m.stage(name, task)
		out <- fmt.Sprintf("%s|%v", reply, err)
	}()
	return out
}

func (m manualParallelRun) task(id string) marshal.Task {
	m.t.Helper()
	run, err := m.service.Snapshot(m.ctx, m.runID)
	if err != nil {
		m.t.Fatal(err)
	}
	i := taskIndex(run, id)
	if i < 0 {
		m.t.Fatalf("task %s is not in the run", id)
	}
	return run.Tasks[i]
}

func manualAnswer(t *testing.T, what string, out <-chan string) string {
	t.Helper()
	select {
	case got := <-out:
		return got
	case <-time.After(manualParallelStep):
		t.Fatalf("%s did not answer", what)
		return ""
	}
}

func TestChatManualBuildsWaitForStageAndWorkerCapacity(t *testing.T) {
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	ctx, cancel := context.WithCancel(ctx)
	ids := []string{first.TaskID, "order-2", "order-3", "order-4", "order-5"}
	held := holdManualBuilds(service, ids...)
	// v0.9.0: an order naming a worker whose CLI is not on PATH is refused;
	// put a fixture claude CLI there (its turns are never used here). The
	// order checks the named worker against the CLI on PATH
	// (currentHarnessProfileForModel reads installedCLIVersion), so the
	// service reports that same version; a profile saved for another version
	// sends the check to a real probe of the fixture CLI.
	installFixtureCLI(t, "claude", "")
	service.InstalledVersion = func(ctx context.Context, provider string) string {
		if version := installedCLIVersion(ctx, provider); version != "" {
			return version
		}
		return "test-worker"
	}
	strongFixtureProviders(t, r, service, "codex", "claude")
	// order-4 and order-5 name claude without a model: they take its built-in
	// default sonnet-5.5, which the order checks against the profile.
	checkedFixtureModel(t, r, "claude", "sonnet-5.5")
	var builds sync.WaitGroup
	defer func() {
		cancel()
		builds.Wait()
	}()
	settings, err := r.Store().GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ProviderLimits.Codex, settings.Value.GlobalCap = 2, 3
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings.Value, settings.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	add := func(id string, provider string) ManualOrderResult {
		t.Helper()
		order := manualOrderFor(id)
		order.Provider = provider
		result, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-"+id, order)
		if err != nil || result.RunID != first.RunID || result.TaskID != id {
			t.Fatalf("order %s = %+v, %v", id, result, err)
		}
		return result
	}
	done := map[string]<-chan string{}
	start := func(order ManualOrderResult) <-chan string {
		waiting, result := make(chan string, 4), make(chan string, 1)
		done[order.TaskID] = result
		builds.Go(func() {
			buildCtx := WithManualBuildQueue(WithMarshalChatOrder(ctx), order.TaskDigest, func(reason string) {
				waiting <- reason
			})
			reply, err := r.ManualRunStage(buildCtx, service, order.RunID, order.Revision, "build", order.TaskID)
			result <- fmt.Sprintf("%s|%v", reply, err)
		})
		return waiting
	}
	expectWaiting := func(id, reason string, waiting <-chan string) {
		t.Helper()
		if got := manualAnswer(t, id+" waiting", waiting); !strings.Contains(got, reason) {
			t.Fatalf("%s waiting = %q, want %q", id, got, reason)
		}
	}
	expectStarted := func(id string) {
		t.Helper()
		select {
		case req := <-held.entered:
			if got := req.Task.PlanTaskID; got != id {
				t.Fatalf("worker started for %s, want %s", got, id)
			}
		case got := <-done[id]:
			t.Fatalf("%s finished without starting: %s", id, got)
		case <-time.After(manualParallelStep):
			t.Fatalf("worker did not start for %s", id)
		}
	}
	func() {
		writer := service.runWriter(first.RunID)
		writer.mu.Lock()
		defer writer.mu.Unlock()
		writer.setLongStep("review")
		defer writer.setLongStep("")
		expectWaiting(first.TaskID, "another step", start(first))
	}()
	expectStarted(first.TaskID)
	start(add(ids[1], ""))
	expectStarted(ids[1])
	expectWaiting(ids[2], "codex worker cap of 2", start(add(ids[2], "")))
	start(add(ids[3], "claude"))
	expectStarted(ids[3])
	expectWaiting(ids[4], "global worker cap of 3", start(add(ids[4], "claude")))
	held.free(ids[3])
	expectStarted(ids[4])
	held.free(first.TaskID)
	expectStarted(ids[2])
	for _, id := range ids {
		held.free(id)
		if got := manualAnswer(t, id+" build", done[id]); !strings.Contains(got, "Build finished") || !strings.HasSuffix(got, "|<nil>") {
			t.Fatalf("%s build = %q", id, got)
		}
	}
}

// Two independent tasks of one Manual run build at the same moment, each in
// its own worktree, and both hand-ins are saved.
func TestManualTwoTasksBuildAtOnce(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	held := holdManualBuilds(m.service, first, second)
	builtFirst := m.start("build", first)
	one := held.waitEntered(t, "build of "+first)
	waitManualBuildSetup(t, m.service, m.runID)
	builtSecond := m.start("build.skip-tests", second)
	var two driver.Request
	select {
	case two = <-held.entered:
	case got := <-builtSecond:
		t.Fatalf("build of %s while %s builds = %q", second, first, got)
	case <-time.After(manualParallelStep):
		t.Fatalf("build of %s did not start while %s builds", second, first)
	}
	waitManualBuildSetup(t, m.service, m.runID)
	if one.Task.PlanTaskID != first || two.Task.PlanTaskID != second {
		t.Fatalf("workers started for %s and %s", one.Task.PlanTaskID, two.Task.PlanTaskID)
	}
	if one.Worktree == "" || one.Worktree == two.Worktree {
		t.Fatalf("worktrees = %q and %q, want two different ones", one.Worktree, two.Worktree)
	}
	for _, id := range []string{first, second} {
		if state := m.task(id).State; state != marshal.Dispatched {
			t.Fatalf("%s while both build = %s", id, state)
		}
	}
	attempts, err := m.r.Store().ManualAttempts(m.ctx, m.r.ProjectID(), m.runID)
	if err != nil {
		t.Fatal(err)
	}
	running := map[string]bool{}
	for _, a := range attempts {
		if a.Stage == "build" && a.Finished.IsZero() {
			running[a.TaskID] = true
		}
	}
	if !running[first] || !running[second] {
		t.Fatalf("running build attempts = %v, want both tasks", running)
	}
	// Both workers end together: neither save loses the other's.
	held.free(first)
	held.free(second)
	for id, out := range map[string]<-chan string{first: builtFirst, second: builtSecond} {
		if got := manualAnswer(t, "build of "+id, out); !strings.HasSuffix(got, "|<nil>") || !strings.Contains(got, "Build finished") {
			t.Fatalf("build of %s = %q", id, got)
		}
	}
	for _, id := range []string{first, second} {
		task := m.task(id)
		if task.State != marshal.HandedIn || task.ResultCommit == "" {
			t.Fatalf("%s after both builds = %s, result %q", id, task.State, task.ResultCommit)
		}
	}
	for id, out := range map[string]<-chan string{first: m.start("merge", first)} {
		if got := manualAnswer(t, "merge of "+id, out); !strings.Contains(got, "is merged") {
			t.Fatalf("merge of %s = %q", id, got)
		}
	}
	if got := manualAnswer(t, "merge of "+second, m.start("merge", second)); !manualDelivered(got) {
		t.Fatalf("merge of %s = %q", second, got)
	}
	for _, name := range []string{"order-1.txt", "order-2.txt"} {
		if _, err := os.Stat(filepath.Join(m.r.ProjectRoot(), name)); err != nil {
			t.Fatalf("%s is not on the owner's branch: %v", name, err)
		}
	}
}

// A finished task is merged while another task of the same run still builds:
// the merge is applied at once and the build carries on to its hand-in.
func TestManualMergeWhileAnotherBuilds(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("build of %s = %q, %v", first, reply, err)
	}
	held := holdManualBuilds(m.service, second)
	built := m.start("build.skip-tests", second)
	held.waitEntered(t, "build of "+second)
	began := time.Now()
	got := manualAnswer(t, "merge of "+first+" while "+second+" builds", m.start("merge", first))
	if !strings.HasSuffix(got, "|<nil>") || !strings.Contains(got, first+" is merged") {
		t.Fatalf("merge of %s while %s builds = %q", first, second, got)
	}
	if took := time.Since(began); took > manualParallelStep/2 {
		t.Fatalf("merge of %s waited %s behind the build of %s", first, took, second)
	}
	if state := m.task(first).State; state != marshal.Merged {
		t.Fatalf("%s after its merge = %s", first, state)
	}
	if state := m.task(second).State; state != marshal.Dispatched {
		t.Fatalf("%s after the merge of %s = %s, want it still building", second, first, state)
	}
	select {
	case got := <-built:
		t.Fatalf("the merge of %s ended the build of %s: %q", first, second, got)
	default:
	}
	held.free(second)
	if got := manualAnswer(t, "build of "+second, built); !strings.HasSuffix(got, "|<nil>") || !strings.Contains(got, "Build finished") {
		t.Fatalf("build of %s after the merge of %s = %q", second, first, got)
	}
	if task := m.task(second); task.State != marshal.HandedIn || task.ResultCommit == "" {
		t.Fatalf("%s after its build = %s, result %q", second, task.State, task.ResultCommit)
	}
	if got := manualAnswer(t, "merge of "+second, m.start("merge", second)); !manualDelivered(got) {
		t.Fatalf("merge of %s = %q", second, got)
	}
}

// A queued task is given to another worker while another task of the same
// run builds: the reassignment is applied at once, not queued behind it.
func TestManualReassignWhileAnotherBuilds(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	// v0.9.0 / v0.9.13: the new worker must be an installed CLI with a
	// checked strong model; put a fixture claude CLI on PATH.
	installFixtureCLI(t, "claude", "")
	strongFixtureProviders(t, m.r, m.service, "claude")
	held := holdManualBuilds(m.service, first)
	built := m.start("build", first)
	held.waitEntered(t, "build of "+first)
	type receipt struct {
		command marshal.RunCommand
		err     error
	}
	done := make(chan receipt, 1)
	go func() {
		row, err := m.r.Store().GetMarshalRun(m.ctx, m.r.ProjectID(), m.runID)
		if err != nil {
			done <- receipt{err: err}
			return
		}
		envelope := CommandEnvelope{ProjectID: m.r.ProjectIdentity(), SessionID: m.runID, TargetID: second, ExpectedVersion: row.Revision, IdempotencyKey: "command-reassign-" + second}
		command, err := m.service.CommandRun(m.ctx, envelope, RunCommandInput{Operation: "reassign", TaskID: second, Worker: "claude", Reason: "operator reassignment"})
		done <- receipt{command, err}
	}()
	select {
	case got := <-done:
		if got.err != nil || got.command.State != "applied" {
			t.Fatalf("reassign of %s while %s builds = %s (%s), %v", second, first, got.command.State, got.command.Detail, got.err)
		}
	case <-time.After(manualParallelStep):
		t.Fatalf("reassign of %s waited behind the build of %s", second, first)
	}
	if task := m.task(second); task.Worker != "claude" || task.State != marshal.Queued {
		t.Fatalf("%s after the reassignment = %s on %s", second, task.State, task.Worker)
	}
	if state := m.task(first).State; state != marshal.Dispatched {
		t.Fatalf("%s after the reassignment of %s = %s, want it still building", first, second, state)
	}
	select {
	case got := <-built:
		t.Fatalf("the reassignment of %s ended the build of %s: %q", second, first, got)
	default:
	}
	held.free(first)
	if got := manualAnswer(t, "build of "+first, built); !strings.HasSuffix(got, "|<nil>") || !strings.Contains(got, "Build finished") {
		t.Fatalf("build of %s after the reassignment = %q", first, got)
	}
	if task := m.task(first); task.State != marshal.HandedIn {
		t.Fatalf("%s after its build = %s", first, task.State)
	}
	// The reassigned task builds on its new worker. The owner's choice is
	// refused when its CLI is not installed, and the fixture's claude worker
	// has no CLI on PATH: report it installed.
	m.service.InstalledVersion = func(context.Context, string) string { return "1.0" }
	strongFixtureProviders(t, m.r, m.service, "codex", "claude")
	if reply, err := m.stage("build.skip-tests", second); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build of %s on its new worker = %q, %v", second, reply, err)
	}
	if task := m.task(second); task.Worker != "claude" || task.State != marshal.HandedIn {
		t.Fatalf("%s after its build = %s on %s", second, task.State, task.Worker)
	}
}

// A queued task whose files overlap a task merged before its build starts
// from the merged work instead of being refused as built on a stale base.
func TestManualOverlappingQueuedTaskBuildsAfterMerge(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Instructions: "Append a line to order-1.txt and create order-2.txt.", Files: []string{"order-1.txt", "order-2.txt"}})
	if err != nil || second.RunID != first.RunID {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	m := manualParallelRun{t, ctx, r, service, first.RunID}
	if reply, err := m.stage("build", first.TaskID); err != nil {
		t.Fatalf("build of %s = %q, %v", first.TaskID, reply, err)
	}
	if reply, err := m.stage("merge", first.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s = %q, %v", first.TaskID, reply, err)
	}
	reply, err := m.stage("build.skip-tests", second.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build of the overlapping queued %s after the merge = %q, %v", second.TaskID, reply, err)
	}
	task := m.task(second.TaskID)
	if task.State != marshal.HandedIn {
		t.Fatalf("%s after its build = %s", second.TaskID, task.State)
	}
	if out := marshalGit(t, r.ProjectRoot(), "merge-base", "--is-ancestor", m.task(first.TaskID).ResultCommit, task.ResultCommit); strings.TrimSpace(out) != "" {
		t.Fatalf("%s was not built on the merged work: %q", second.TaskID, out)
	}
}

// A pause set while a task builds (here by another task's worker failing its
// sign-in) is neither cleared nor overridden by that build's hand-in, and no
// further build starts until the pause is resolved.
func TestManualHandInKeepsAnotherTasksPause(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	held := holdManualBuilds(m.service, first)
	built := m.start("build", first)
	held.waitEntered(t, "build of "+first)
	writer := m.service.runWriter(m.runID)
	writer.mu.Lock()
	run, rev, err := m.service.load(m.ctx, m.runID)
	if err == nil {
		pauseMarshal(&run, marshal.Pause{Reason: "worker sign-in expired", Code: marshal.CodeWorkerAuth, ResumeState: run.State})
		err = m.service.save(m.ctx, m.runID, run, rev)
	}
	writer.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	held.free(first)
	if got := manualAnswer(t, "build of "+first, built); !strings.HasSuffix(got, "|<nil>") {
		t.Fatalf("build of %s = %q", first, got)
	}
	after, err := m.service.Snapshot(m.ctx, m.runID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != marshal.AwaitingUser || after.Pause == nil || after.Pause.Code != marshal.CodeWorkerAuth {
		t.Fatalf("run after the hand-in = %s, pause %+v; the pause must stay", after.State, after.Pause)
	}
	if task := m.task(first); task.State != marshal.HandedIn {
		t.Fatalf("%s after its hand-in = %s", first, task.State)
	}
	if reply, err := m.stage("build.skip-tests", second); err == nil {
		t.Fatalf("a build started while the run is paused: %q", reply)
	}
	if task := m.task(second); task.State != marshal.Queued {
		t.Fatalf("%s while the run is paused = %s", second, task.State)
	}
}

// Two tasks with overlapping files build at the same time from the same base
// and are merged one after the other: the second merge is re-checked against
// the first and never silently overwrites it.
func TestManualOverlappingBuildsMergedInTurnNeverOverwrite(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Instructions: "Rewrite order-1.txt and create order-2.txt.", Files: []string{"order-1.txt", "order-2.txt"}})
	if err != nil || second.RunID != first.RunID {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	m := manualParallelRun{t, ctx, r, service, first.RunID}
	held := holdManualBuilds(service, first.TaskID, second.TaskID)
	// order-2's worker also writes order-1.txt, differently.
	inner := service.Drivers["codex"].(manualTestWorker).Governed
	wrapped := inner
	wrapped.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.Task.PlanTaskID == second.TaskID {
			if err := os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("from order-2\n"), 0o600); err != nil {
				return nil, err
			}
		}
		return inner.Run(ctx, req)
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{wrapped}}
	builtFirst := m.start("build", first.TaskID)
	held.waitEntered(t, "build of "+first.TaskID)
	waitManualBuildSetup(t, service, first.RunID)
	builtSecond := m.start("build.skip-tests", second.TaskID)
	select {
	case <-held.entered:
	case got := <-builtSecond:
		t.Fatalf("build of %s while %s builds = %q", second.TaskID, first.TaskID, got)
	case <-time.After(manualParallelStep):
		t.Fatalf("build of %s: its worker did not start", second.TaskID)
	}
	held.free(first.TaskID)
	held.free(second.TaskID)
	for id, out := range map[string]<-chan string{first.TaskID: builtFirst, second.TaskID: builtSecond} {
		if got := manualAnswer(t, "build of "+id, out); !strings.HasSuffix(got, "|<nil>") {
			t.Fatalf("build of %s = %q", id, got)
		}
	}
	if m.task(first.TaskID).BaseCommit != m.task(second.TaskID).BaseCommit {
		t.Fatal("the two builds did not start from the same base")
	}
	if got := manualAnswer(t, "merge of "+first.TaskID, m.start("merge", first.TaskID)); !strings.Contains(got, "is merged") {
		t.Fatalf("merge of %s = %q", first.TaskID, got)
	}
	got := manualAnswer(t, "merge of "+second.TaskID, m.start("merge", second.TaskID))
	if task := m.task(second.TaskID); task.State == marshal.Merged {
		t.Fatalf("the overlapping %s merged over %s without a re-check: %q", second.TaskID, first.TaskID, got)
	}
	run, err := service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	integration := marshalGit(t, r.ProjectRoot(), "show", integrationBranch(first.RunID, run)+":order-1.txt")
	if integration != "done" {
		t.Fatalf("order-1.txt on the run's merged work = %q, want order-1's own work kept", integration)
	}
	t.Logf("second merge answered: %s", got)
}

// An order names the task the owner saw. Another task's change does not refuse
// it; a change of the task itself does, and nothing is merged.
func TestManualOrderIsBoundToItsOwnTask(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("build of %s = %q, %v", first, reply, err)
	}
	seen, err := m.r.Store().GetMarshalRun(m.ctx, m.r.ProjectID(), m.runID)
	if err != nil {
		t.Fatal(err)
	}
	digest := TaskCommandDigest(seen.Value.Tasks[taskIndex(seen.Value, first)])
	if reply, err := m.stage("build", second); err != nil {
		t.Fatalf("build of %s = %q, %v", second, reply, err)
	}
	row, err := m.r.Store().GetMarshalRun(m.ctx, m.r.ProjectID(), m.runID)
	if err != nil || row.Revision == seen.Revision {
		t.Fatalf("the run did not move: %d, %v", row.Revision, err)
	}
	stale := WithManualTaskTarget(m.ctx, TaskCommandDigest(marshal.Task{PlanTaskID: first}))
	for _, revision := range []int64{seen.Revision, row.Revision} {
		if reply, err := m.r.ManualRunStage(stale, m.service, m.runID, revision, "merge", first); !errors.Is(err, model.ErrConflict) || !strings.Contains(err.Error(), first+" changed after you gave this order") {
			t.Fatalf("merge of a changed task = %q, %v", reply, err)
		}
	}
	if state := m.task(first).State; state != marshal.HandedIn {
		t.Fatalf("%s after the refused merge = %s", first, state)
	}
	if reply, err := m.r.ManualRunStage(WithManualTaskTarget(m.ctx, digest), m.service, m.runID, seen.Revision, "merge", first); err != nil || !strings.Contains(reply, first+" is merged") {
		t.Fatalf("merge of %s after %s changed = %q, %v", first, second, reply, err)
	}
}

// A Manual delivery cut off before the branch moved is delivered by the same
// merge again. A checkout that Git left half updated holds the run until the
// files are back, and then delivers as well.
func TestManualDeliveryCutOffIsDeliveredAgain(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprintf("partly updated %v", partial), func(t *testing.T) {
			m, first, second := manualParallelFixture(t)
			for _, step := range [][2]string{{"build", first}, {"merge", first}, {"build", second}} {
				if reply, err := m.stage(step[0], step[1]); err != nil {
					t.Fatalf("%v = %q, %v", step, reply, err)
				}
			}
			root := m.r.ProjectRoot()
			// The owner's own unrelated file never counts as Marshal's.
			if err := os.WriteFile(filepath.Join(root, "own-notes.txt"), []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := marshalGit(t, root, "rev-parse", "HEAD")
			half := filepath.Join(root, "order-2.txt")
			var cut marshal.Run
			m.service.lifecycleBoundary = func(kind, boundary string) error {
				if kind != "close" || boundary != "authorized" {
					return nil
				}
				run, err := m.service.Snapshot(m.ctx, m.runID)
				if err != nil {
					return err
				}
				cut = run
				if partial {
					if err := os.WriteFile(half, []byte("half"), 0o600); err != nil {
						return err
					}
				}
				return errors.New("the process is gone")
			}
			_, _ = m.stage("merge", second)
			m.service.lifecycleBoundary = nil
			if cut.Operation == nil || marshalGit(t, root, "rev-parse", "HEAD") != before {
				t.Fatal("the delivery was not cut off before the branch moved")
			}
			// A lost process settles nothing: the next start finds the run as
			// it was saved at the cut.
			row, err := m.r.Store().GetMarshalRun(m.ctx, m.r.ProjectID(), m.runID)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.service.save(m.ctx, m.runID, cut, row.Revision); err != nil {
				t.Fatal(err)
			}
			if err := m.service.RecoverPendingOperations(m.ctx); err != nil {
				t.Fatal(err)
			}
			run, err := m.service.Snapshot(m.ctx, m.runID)
			if err != nil {
				t.Fatal(err)
			}
			if partial {
				if run.Operation == nil || run.Pause == nil || !strings.Contains(run.Pause.Reason, "partly updated: order-2.txt") {
					t.Fatalf("a half updated checkout is not held: %+v", run.Pause)
				}
				if err := os.Remove(half); err != nil {
					t.Fatal(err)
				}
				if err := m.service.RecoverPendingOperations(m.ctx); err != nil {
					t.Fatal(err)
				}
				if run, err = m.service.Snapshot(m.ctx, m.runID); err != nil {
					t.Fatal(err)
				}
			}
			if run.State != marshal.Verifying || run.Operation != nil || run.Pause != nil {
				t.Fatalf("after recovery = %s, pause %+v", run.State, run.Pause)
			}
			if reply, err := m.stage("merge", second); err != nil || !strings.Contains(reply, "delivered") {
				t.Fatalf("merge again = %q, %v", reply, err)
			}
			if _, err := os.Stat(half); err != nil {
				t.Fatalf("the work is not on the owner's branch: %v", err)
			}
		})
	}
}
