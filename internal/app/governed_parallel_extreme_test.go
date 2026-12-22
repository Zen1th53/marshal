//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/projectid"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/goalintake"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
)

type lanePreparedProvider struct {
	provider string
	started  chan string
	release  <-chan struct{}
}

type parallelOpenCodeRunner struct {
	started chan adapter.Command
	release <-chan struct{}
}

func TestProcess05OpenCodeExitZeroProviderFailure(t *testing.T) {
	cases := slices.Concat(openCodeErrorCases, []openCodeErrorCase{{"short quota", openCodeShortLimitMessage, openCodeShortRetryDelay}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			providerHealth.Clear("opencode")
			t.Cleanup(func() { providerHealth.Clear("opencode") })
			r, binding, _, _ := requiredContextFixture(t)
			ctx := sessionmcp.WithWorkerServerFactory(t.Context(), func(sessionmcp.WorkerHostSpec) (sessionmcp.WorkerServer, error) {
				return func(context.Context, io.Reader, io.Writer) error { return nil }, nil
			})
			r.adapters = map[string]adapter.Adapter{"opencode": opencode.NewWithRequiredVersion("/prepared/opencode", openCodeErrorRunner(tc.message), "", "")}
			req := planCreateRequest()
			req.SessionID, req.ProjectID = binding.Session, projectid.ID(r.ProjectIdentity())
			capacity := goalintake.UnknownCapacity("opencode", true)
			req.Candidates[0].Provider, req.Candidates[0].Capacity = "opencode", capacity
			harness := &req.HarnessCandidates[0]
			harness.Provider, harness.Profile.Harness, harness.Capacity = "opencode", "opencode", capacity
			if _, err := r.Plans().Create(ctx, req); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Plans().Approve(ctx, req.ProjectID); err != nil {
				t.Fatal(err)
			}
			if _, err := r.RegisterAgent(ctx, RegisterAgentRequest{Name: "worker", Role: model.RoleDeveloper, ModelProvider: "opencode"}); err != nil {
				t.Fatal(err)
			}
			service := r.Execution()
			run, err := service.StartRun(ctx, req.SessionID, req.ProjectID)
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			executed, err := service.ExecuteRun(ctx, run.RunID)
			if err == nil && executed.State == execution.RunNeedsApproval {
				if err := service.Approve(ctx, executed.Tasks["fix"].ApprovalID, "operator", "reviewed"); err != nil {
					t.Fatal(err)
				}
				executed, err = service.ExecuteRun(ctx, run.RunID)
			}
			if executed == nil || !strings.Contains(executed.Tasks["fix"].LastFailureReason, tc.message) {
				t.Fatalf("expected a failed Process 05 task with provider detail, got %+v, %v", executed, err)
			}
			checkSafeOpenCodeFailure(t, executed.Tasks["fix"].LastFailureReason)
			if tc.delay > 0 {
				checkOpenCodeReset(t, started, tc.delay)
			} else {
				checkOpenCodeCooling(t, false)
			}
			stored, loadErr := service.GetRun(ctx, run.RunID)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			// Of a failed worker the reason is kept as its output, and never as
			// a finished run.
			bound := marshal.Run{Process05Bound: true, PlanID: stored.PlanID, PlanVersion: stored.PlanVersion}
			if out := r.evidenceOutput(ctx, bound, "fix", started); out.stdout != "" || out.stderr == "" || out.exitCode != nil {
				t.Errorf("output of the failed worker = %+v", out)
			}
			if out := r.evidenceOutput(ctx, bound, "fix", time.Now().Add(time.Hour)); out.stderr != "" {
				t.Errorf("a later worker got the earlier output: %+v", out)
			}
			task := stored.Tasks["fix"]
			if tc.delay > 0 {
				// The direct execution fixture may remove its failed worker
				// worktree. Give the Marshal bridge a checkout to scan.
				task.WorktreePath = runtimeRepo(t).Path()
				stored.Tasks["fix"] = task
				if _, armErr := r.armHoneypot(task.WorktreePath); armErr != nil {
					t.Fatal(armErr)
				}
			}
			dispatchRequest := driver.Request{Task: marshal.Task{PlanTaskID: task.TaskID, Worker: "opencode"}}
			failure := r.process05ProviderFailure(ctx, dispatchRequest, &stored, errors.New("one or more tasks failed"))
			var limitErr *providerLimitError
			if tc.delay == 0 {
				if limited, _, _ := classifyProviderLimitAt(failure, marshal.HandIn{}, nil, time.Now()); limited {
					t.Fatalf("classified a non-quota failure as a limit: %v", failure)
				}
				return
			}
			if !errors.As(failure, &limitErr) || limitErr.resetAt.Before(started.Add(tc.delay)) || limitErr.resetAt.After(time.Now().Add(tc.delay)) {
				t.Fatalf("Process 05 did not preserve its %v reset: %v, %+v", tc.delay, failure, limitErr)
			}
			if limited, _, delay := classifyProviderLimitAt(failure, marshal.HandIn{}, nil, limitErr.resetAt.Add(-2*time.Second)); !limited || delay != 2*time.Second {
				t.Fatalf("Process 05 classification = %v, %v, want true, 2s", limited, delay)
			}
			if limited, _, delay := classifyProviderLimitAt(failure, marshal.HandIn{}, nil, limitErr.resetAt); !limited || delay != 0 {
				t.Fatalf("expired Process 05 classification = %v, %v, want true, 0s", limited, delay)
			}
		})
	}
}

// openCodeStderrRunner fails before the session stream starts: it exits
// non-zero with only stderr text and no structured JSON error event.
type openCodeStderrRunner string

func (r openCodeStderrRunner) Run(_ context.Context, cmd adapter.Command) (adapter.ProcessResult, error) {
	switch cmd.Args[len(cmd.Args)-1] {
	case "--version":
		return adapter.ProcessResult{Stdout: []byte("1.18.16")}, nil
	case "--help":
		return adapter.ProcessResult{Stdout: []byte("run --format json --model")}, nil
	}
	return adapter.ProcessResult{ExitCode: 1, Stderr: []byte(string(r) + "\n")}, nil
}

func TestProcess05OpenCodeStderrOnlyFailureKeepsClassification(t *testing.T) {
	cases := []struct {
		name, stderr, want, kind string
		delay                    time.Duration
	}{
		{"limit", "ERROR rate limit exceeded, retry after 5 minutes", "provider limit: ", "provider quota or rate limit", 5 * time.Minute},
		{"auth", "ERROR not logged in", "authentication failed", providerAuthFailure, 0},
		{"tools", "ERROR mcp client for `marshal` failed: transport channel closed", marshalToolsLostMarker, marshalToolsLost, 0},
		{"other", "ERROR worker startup failed", "errors reported on stderr", "worker process failure", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			providerHealth.Clear("opencode")
			t.Cleanup(func() { providerHealth.Clear("opencode") })
			r, binding, _, _ := requiredContextFixture(t)
			ctx := sessionmcp.WithWorkerServerFactory(t.Context(), func(sessionmcp.WorkerHostSpec) (sessionmcp.WorkerServer, error) {
				return func(context.Context, io.Reader, io.Writer) error { return nil }, nil
			})
			stderr := tc.stderr + " " + openCodeTestSecret + " opaque-upstream-response"
			r.adapters = map[string]adapter.Adapter{"opencode": opencode.NewWithRequiredVersion("/prepared/opencode", openCodeStderrRunner(stderr), "", "")}
			req := planCreateRequest()
			req.SessionID, req.ProjectID = binding.Session, projectid.ID(r.ProjectIdentity())
			capacity := goalintake.UnknownCapacity("opencode", true)
			req.Candidates[0].Provider, req.Candidates[0].Capacity = "opencode", capacity
			harness := &req.HarnessCandidates[0]
			harness.Provider, harness.Profile.Harness, harness.Capacity = "opencode", "opencode", capacity
			if _, err := r.Plans().Create(ctx, req); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Plans().Approve(ctx, req.ProjectID); err != nil {
				t.Fatal(err)
			}
			if _, err := r.RegisterAgent(ctx, RegisterAgentRequest{Name: "worker", Role: model.RoleDeveloper, ModelProvider: "opencode"}); err != nil {
				t.Fatal(err)
			}
			service := r.Execution()
			run, err := service.StartRun(ctx, req.SessionID, req.ProjectID)
			if err != nil {
				t.Fatal(err)
			}
			executed, err := service.ExecuteRun(ctx, run.RunID)
			if err == nil && executed.State == execution.RunNeedsApproval {
				if err := service.Approve(ctx, executed.Tasks["fix"].ApprovalID, "operator", "reviewed"); err != nil {
					t.Fatal(err)
				}
				executed, err = service.ExecuteRun(ctx, run.RunID)
			}
			if executed == nil {
				t.Fatalf("expected a failed Process 05 task, got %v", err)
			}
			task := executed.Tasks["fix"]
			reason := task.LastFailureReason
			if !strings.Contains(reason, openCodeFailureSummary) || !strings.Contains(reason, tc.want) {
				t.Fatalf("stderr-only failure lost its classification: %q", reason)
			}
			checkSafeOpenCodeFailure(t, reason)
			if strings.Contains(reason, tc.stderr) {
				t.Fatalf("failure reason includes raw stderr: %q", reason)
			}
			failure := process05TaskFailure(*executed, task)
			if failure == nil {
				t.Fatal("missing recorded task failure")
			}
			checkSafeOpenCodeFailure(t, failure.Error())
			if kind, _ := classifyInfraFailure(failure.Error()); kind != tc.kind {
				t.Fatalf("infra classification = %q, want %q", kind, tc.kind)
			}
			if limited, _, delay := classifyProviderLimit(failure, marshal.HandIn{}, nil); limited != (tc.delay > 0) || delay != tc.delay {
				t.Fatalf("limit classification = %v, %v for %q", limited, delay, reason)
			}
			if tc.delay > 0 {
				if err := failedTaskFailoverJustified(*executed, task, events.Event{}); err != nil {
					t.Fatalf("recorded limit did not justify failover: %v", err)
				}
			}
		})
	}
}

func (r parallelOpenCodeRunner) Run(ctx context.Context, cmd adapter.Command) (adapter.ProcessResult, error) {
	switch {
	case slices.Equal(cmd.Args, []string{"--version"}):
		return adapter.ProcessResult{Stdout: []byte("2.4.1")}, nil
	case slices.Equal(cmd.Args, []string{"run", "--help"}):
		return adapter.ProcessResult{Stdout: []byte("opencode run\n--format json\n--model\n--standalone\n")}, nil
	}
	start := time.Now()
	execution.AcknowledgeWorkerLaunch(ctx)
	cmd.Heartbeat()
	r.started <- cmd
	select {
	case <-r.release:
	case <-ctx.Done():
		return adapter.ProcessResult{}, ctx.Err()
	}
	var task struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(cmd.Args[len(cmd.Args)-1], "Execute this MARSHAL task envelope:\n")), &task); err != nil {
		return adapter.ProcessResult{}, err
	}
	// Task IDs are unique, and the request includes exactly one target file.
	for _, name := range []string{"first.txt", "second.txt", "third.txt"} {
		if strings.Contains(task.Title, "write "+name) {
			if err := os.WriteFile(filepath.Join(cmd.Dir, name), []byte("done\n"), 0600); err != nil {
				return adapter.ProcessResult{}, err
			}
			event := fmt.Sprintf("{\"type\":\"text\",\"sessionID\":%q,\"part\":{\"text\":\"done\"}}\n", "session-"+name)
			return adapter.ProcessResult{Stdout: []byte(event), StartedAt: start, EndedAt: time.Now()}, nil
		}
	}
	return adapter.ProcessResult{}, fmt.Errorf("no fixture file in task title %q", task.Title)
}

func TestExtremeGovernedRuntimeSameOpenCodeModelOverlaps(t *testing.T) {
	const selector = "opencode-go/test-model"
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ctx = sessionmcp.WithWorkerServerFactory(ctx, func(sessionmcp.WorkerHostSpec) (sessionmcp.WorkerServer, error) {
		return func(context.Context, io.Reader, io.Writer) error { return nil }, nil
	})
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_DB", "operator.db")
	t.Setenv("OPENCODE_PTY_SOCKET_DIR", "/operator/shared")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "{}")
	started := make(chan adapter.Command, 3)
	release := make(chan struct{})
	runtime, err := OpenWithOptions(ctx, repo.Path(), Options{Adapters: map[string]adapter.Adapter{
		"opencode": opencode.NewWithRequiredVersion("/prepared/opencode", parallelOpenCodeRunner{started: started, release: release}, "other-model", ""),
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	requiredTestAcceptedProjectContract(t, runtime)
	goal := planGoal()
	goal.ProjectID = requiredProcess05TestProjectID(runtime, goal.ProjectID)
	goal.Risk = model.R1
	goal.SuccessCriteria = []string{"outputs exist"}
	goal.BudgetLimits = &model.BudgetLimit{MaxModelCalls: 3}
	if err := runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.RegisterAgent(ctx, RegisterAgentRequest{Name: "OpenCode worker", Role: model.RoleDeveloper, ModelProvider: "opencode", ModelName: selector}); err != nil {
		t.Fatal(err)
	}
	capacity := goalintake.UnknownCapacity("opencode", true)
	profile := model.HarnessProfile{Harness: "opencode", InstalledVersion: "2.4.1", SupportedModels: []string{selector}, DefaultModel: selector,
		ProbeEvidenceID: "EV-provider", ProbedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour)}
	req := CreatePlanRequest{
		SessionID: goal.SessionID, ProjectID: projectid.ID(goal.ProjectID), Mode: plan.ModeUltra,
		Assessment: goalintake.Assessment{
			Complexity: goalintake.LevelLow, Ambiguity: goalintake.LevelLow, BlastRadius: goalintake.LevelLow,
			Privilege: goalintake.LevelLow, Reversibility: goalintake.LevelLow, ExternalEffects: goalintake.LevelLow,
			DataSensitivity: goalintake.LevelLow, DependencyDepth: goalintake.LevelLow,
			VerificationDifficulty: goalintake.LevelLow, OperationalCriticality: goalintake.LevelLow,
		},
		Checks:     map[string][]string{},
		Candidates: []goalintake.Candidate{{Provider: "opencode", Model: selector, Capacity: capacity, Governance: constitution.GovernanceVerified}},
		HarnessCandidates: []plan.HarnessCandidate{{
			Profile:          profile,
			InstalledVersion: "2.4.1", Provider: "opencode", Capacity: capacity,
		}},
	}
	for _, id := range []string{"first", "second", "third"} {
		req.Tasks = append(req.Tasks, plan.Task{ID: id, Title: "write " + id + ".txt", Mutating: true, Paths: []string{id + ".txt"}, Criteria: goal.SuccessCriteria})
		req.Checks[id] = []string{"test -f " + id + ".txt"}
	}
	if _, err := runtime.Plans().Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Plans().Approve(ctx, req.ProjectID); err != nil {
		t.Fatal(err)
	}
	service := runtime.Execution()
	parent, err := service.StartRun(ctx, goal.SessionID, req.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	base := repo.HEAD(t)
	if err := service.Engine().SetTaskLaneParent(ctx, parent.RunID, base); err != nil {
		t.Fatal(err)
	}
	type completion struct {
		run *execution.ExecutionRun
		err error
	}
	done := make(chan completion, 3)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel()
	for _, pt := range req.Tasks {
		lane, err := service.Engine().OpenTaskLane(ctx, parent.RunID, pt.ID, base)
		if err != nil {
			t.Fatal(err)
		}
		running.Go(func() {
			run, err := service.ExecuteTaskBound(ctx, lane.RunID, pt.ID, base)
			done <- completion{run, err}
		})
	}
	trees, stateDirs, relays := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for range 3 {
		select {
		case cmd := <-started:
			if !slices.Equal(cmd.Args[:6], []string{"run", "--standalone", "--format", "json", "-m", selector}) || trees[cmd.Dir] {
				t.Fatalf("worker did not get the approved model and its own worktree: %v %s", cmd.Args[:6], cmd.Dir)
			}
			trees[cmd.Dir] = true
			env := map[string]string{}
			for _, entry := range cmd.Env {
				key, value, _ := strings.Cut(entry, "=")
				env[key] = value
			}
			dir := env["OPENCODE_PTY_SOCKET_DIR"]
			if env["OPENCODE_DB"] != "operator.db" || dir == "" || dir == "/operator/shared" || dir != env["XDG_STATE_HOME"] || stateDirs[dir] {
				t.Fatal("OpenCode workers lost the owner database or shared runtime state")
			}
			stateDirs[dir] = true
			var config struct {
				MCP map[string]struct{ Command []string }
			}
			if err := json.Unmarshal([]byte(env["OPENCODE_CONFIG_CONTENT"]), &config); err != nil {
				t.Fatal(err)
			}
			relay := config.MCP["marshal"].Command
			if len(relay) != 7 || relay[2] != "relay" || relays[relay[4]] {
				t.Fatalf("OpenCode workers shared a relay or lost its binding: %v", relay)
			}
			relays[relay[4]] = true
		case result := <-done:
			t.Fatalf("worker ended before all three started: %v %+v", result.err, result.run)
		case <-ctx.Done():
			t.Fatal("three same-model workers did not overlap")
		}
	}
	active, err := service.Engine().GetRun(ctx, parent.RunID)
	if err != nil || active.ParallelCallsReserved != 3 || active.ParallelRetriesReserved != 0 || len(active.TaskLanes) != 3 {
		t.Fatalf("parent accounting differs from three initial attempts: %+v %v", active, err)
	}
	leases := map[string]bool{}
	liveTasks := map[string]execution.TaskExecution{}
	for taskID, runID := range active.TaskLanes {
		lane, err := service.Engine().GetRun(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		task := lane.Tasks[taskID]
		if task.LeaseID == "" || leases[task.LeaseID] || service.Engine().VerifyWorkerMutationLease(task) != nil {
			t.Fatalf("missing, invalid or duplicate lease for %s: %q", taskID, task.LeaseID)
		}
		leases[task.LeaseID] = true
		liveTasks[taskID] = task
	}
	close(release)
	sessions := map[string]bool{}
	for range 3 {
		result := <-done
		if result.err != nil {
			t.Fatalf("OpenCode task failed: %v %+v", result.err, result.run)
		}
		task := result.run.Tasks[result.run.LaneTaskID]
		if task.State != execution.TaskCompletedPendingVerify || task.Attempts != 1 || task.AssignedModel != selector || !trees[task.WorktreePath] {
			t.Fatalf("wrong task outcome: %+v", task)
		}
		if err := service.Engine().VerifyWorkerMutationLease(liveTasks[task.TaskID]); !errors.Is(err, execution.ErrLeaseExpired) {
			t.Fatalf("task %s did not release its lease: %v", task.TaskID, err)
		}
		for _, evidence := range result.run.Evidence {
			if obs := evidence.ProviderObservation; obs != nil {
				if obs.SessionID != "session-"+task.TaskID+".txt" || sessions[obs.SessionID] || obs.RunID != result.run.RunID || obs.CanonicalTaskID != task.CanonicalTaskID || obs.Attempt != 1 {
					t.Fatalf("misattributed provider observation: %+v", obs)
				}
				sessions[obs.SessionID] = true
			}
		}
	}
	if len(sessions) != 3 {
		t.Fatalf("got %d sessions, want three", len(sessions))
	}
	settled, err := service.Engine().GetRun(ctx, parent.RunID)
	if err != nil || settled.BudgetConsumed.ModelCalls != 3 || settled.BudgetConsumed.Retries != 0 {
		t.Fatalf("parent did not charge exactly three calls: %+v %v", settled, err)
	}
	for dir := range stateDirs {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("worker state directory survived exit: %s: %v", dir, err)
		}
	}
}

func (r *lanePreparedProvider) Run(ctx context.Context, cmd adapter.Command) (adapter.ProcessResult, error) {
	result := adapter.ProcessResult{StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC()}
	if len(cmd.Args) == 1 && cmd.Args[0] == "--version" {
		result.Stdout = []byte("1.0.0")
		return result, nil
	}
	if strings.Contains(strings.Join(cmd.Args, " "), "--help") {
		result.Stdout = []byte("--json --sandbox --ephemeral --ignore-user-config --cd --output-format --permission-mode --permission-prompts --strict-mcp-config --add-dir --resume")
		return result, nil
	}
	// A launched provider acknowledges launch (releasing the dispatch barrier
	// and run lock) before it does any work, so lanes genuinely overlap.
	execution.AcknowledgeWorkerLaunch(ctx)
	if cmd.Heartbeat != nil {
		cmd.Heartbeat()
	}
	r.started <- r.provider
	select {
	case <-r.release:
	case <-ctx.Done():
		return result, ctx.Err()
	}
	if err := os.WriteFile(filepath.Join(cmd.Dir, r.provider+".txt"), []byte("done\n"), 0600); err != nil {
		return result, err
	}
	if r.provider == "opencode" {
		result.Stdout = []byte(`{"type":"text","part":{"text":"done"}}` + "\n")
	} else {
		result.Stdout = []byte(`{"result":"done"}` + "\n")
	}
	return result, nil
}

// Actual Runtime-owned Process05 executor calls prepared provider adapters. This
// is a deterministic integration test, not a claim of paid native execution.
func TestExtremeGovernedRuntimeThreeProvidersOverlap(t *testing.T) {
	specs := make(chan sessionmcp.WorkerHostSpec, 3)
	ctx := sessionmcp.WithWorkerServerFactory(t.Context(), func(spec sessionmcp.WorkerHostSpec) (sessionmcp.WorkerServer, error) {
		specs <- spec
		return func(context.Context, io.Reader, io.Writer) error { return nil }, nil
	})
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 3)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	clients := map[string]adapter.Adapter{}
	for _, provider := range []string{"codex", "claude", "opencode"} {
		runner := &lanePreparedProvider{provider: provider, started: started, release: release}
		switch provider {
		case "codex":
			clients[provider] = codex.NewWithModels("/prepared/codex", runner, []codex.ModelInfo{{Slug: "test-model"}}, "test-model")
		case "claude":
			clients[provider] = claude.New("/prepared/claude", runner)
		case "opencode":
			clients[provider] = opencode.NewWithRequiredVersion("/prepared/opencode", runner, "test-model", "")
		}
	}
	runtime, err := OpenWithOptions(ctx, repo.Path(), Options{Adapters: clients})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	requiredTestAcceptedProjectContract(t, runtime)
	goal := planGoal()
	goal.ProjectID = requiredProcess05TestProjectID(runtime, goal.ProjectID)
	goal.Risk = model.R1
	goal.SuccessCriteria = []string{"outputs exist"}
	if err = runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	req := CreatePlanRequest{SessionID: goal.SessionID, ProjectID: projectid.ID(goal.ProjectID), Mode: plan.ModeUltra}
	for _, provider := range []string{"codex", "claude", "opencode"} {
		capacity := goalintake.UnknownCapacity(provider, true)
		req.Tasks = append(req.Tasks, plan.Task{ID: provider, Title: "write " + provider + ".txt", Mutating: true, Paths: []string{provider + ".txt"}, Criteria: goal.SuccessCriteria})
		req.Candidates = append(req.Candidates, goalintake.Candidate{Provider: provider, Model: "test-model", Capacity: capacity, Governance: constitution.GovernanceVerified})
		req.HarnessCandidates = append(req.HarnessCandidates, plan.HarnessCandidate{Profile: model.HarnessProfile{Harness: provider, InstalledVersion: "1.0.0", SupportedModels: []string{"test-model"}, DefaultModel: "test-model", ProbeEvidenceID: "EV-provider", ProbedAt: time.Now().UTC()}, InstalledVersion: "1.0.0", Provider: provider, Capacity: capacity})
		if _, err = runtime.RegisterAgent(ctx, RegisterAgentRequest{Name: provider, Role: model.RoleDeveloper, ModelProvider: provider}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := runtime.Plans().Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	p.Assignments.Assignments = nil
	for _, provider := range []string{"codex", "claude", "opencode"} {
		p.Assignments.Assignments = append(p.Assignments.Assignments, plan.Assignment{Role: plan.RoleDeveloper, Tasks: []string{provider}, Harness: provider, Provider: provider, Model: "test-model", Governance: constitution.GovernanceVerified})
		p.Routes[provider] = plan.Route{Provider: provider, Model: "test-model", Governance: constitution.GovernanceVerified}
	}
	p.Approvals = nil
	if err = runtime.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Plans().Approve(ctx, projectid.ID(goal.ProjectID)); err != nil {
		t.Fatal(err)
	}
	service := runtime.Execution()
	parent, err := service.StartRun(ctx, goal.SessionID, projectid.ID(goal.ProjectID))
	if err != nil {
		t.Fatal(err)
	}
	base := repo.HEAD(t)
	if err = service.Engine().SetTaskLaneParent(ctx, parent.RunID, base); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 3)
	lanes := map[string]string{}
	for _, provider := range []string{"codex", "claude", "opencode"} {
		lane, err := service.Engine().OpenTaskLane(ctx, parent.RunID, provider, base)
		if err != nil {
			t.Fatal(err)
		}
		lanes[provider] = lane.RunID
	}
	for _, provider := range []string{"codex", "claude", "opencode"} {
		go func(id, task string) {
			run, err := service.ExecuteTaskBound(ctx, id, task, base)
			if err != nil && run != nil {
				err = fmt.Errorf("%w: %s", err, run.Tasks[task].LastFailureReason)
			}
			if err == nil && run.Tasks[task].State != execution.TaskCompletedPendingVerify {
				t.Errorf("%s state=%s", task, run.Tasks[task].State)
			}
			done <- err
		}(lanes[provider], provider)
	}
	seen := map[string]bool{}
	for range 3 {
		select {
		case provider := <-started:
			seen[provider] = true
		case err := <-done:
			t.Fatalf("governed executor refused before provider overlap: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("governed provider executors did not overlap")
		}
	}
	if len(seen) != 3 {
		t.Fatal("not all governed providers reached process boundary")
	}
	var bindings []sessionmcp.WorkerHostSpec
	principals := map[string]bool{}
	for range 3 {
		spec := <-specs
		bindings = append(bindings, spec)
		if spec.Runtime != runtime || spec.Root != runtime.ProjectRoot() || spec.PrincipalID == "worker" || spec.TaskID == "" || spec.Validate(ctx) != nil {
			t.Fatal("admitted Process05 worker lost authentic runtime/task/principal binding")
		}
		principals[spec.PrincipalID] = true
		proofCtx := spec.RequestContext(ctx)
		if allowed, err := runtime.authorizeBoundWorkerSourceRead(proofCtx, spec.PrincipalID, spec.TaskID); err != nil || !allowed {
			t.Fatalf("approved source read required fabricated memory grant: %v", err)
		}
		readOnly := authz.Principal{ID: spec.PrincipalID, Role: authz.Role{Name: "worker", Authorities: []authz.Authority{authz.AuthorityTaskPlan}}}
		if _, err := runtime.Memory().ListTaskSlots(proofCtx, readOnly, runtime.ProjectID(), spec.TaskID); err == nil {
			t.Fatal("derived source attestation granted working-memory slots")
		}
		if allowed, err := runtime.authorizeBoundWorkerSourceRead(proofCtx, "marshal", spec.TaskID); err == nil || allowed {
			t.Fatal("worker context allowed principal substitution")
		}
		if allowed, err := runtime.authorizeBoundWorkerSourceRead(proofCtx, spec.PrincipalID, "TASK-foreign"); err == nil || allowed {
			t.Fatal("worker context allowed canonical task substitution")
		}
	}
	if len(principals) != 3 {
		t.Fatal("provider workers shared a synthetic principal")
	}
	// Canonical registered identity changes revoke an existing host binding,
	// without replacing the caller from a model-supplied role or argument.
	chosen := bindings[0]
	agent, err := runtime.Store().GetAgent(ctx, chosen.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	originalProvider := agent.ModelProvider
	agent.ModelProvider = "foreign-provider"
	agent, err = runtime.Store().UpdateAgent(ctx, agent, agent.Revision)
	if err != nil || chosen.Validate(ctx) == nil {
		t.Fatal("reassigned provider kept old worker authority")
	}
	agent.ModelProvider = originalProvider
	agent.Status = model.AgentDisabled
	agent, err = runtime.Store().UpdateAgent(ctx, agent, agent.Revision)
	if err != nil || chosen.Validate(ctx) == nil {
		t.Fatal("disabled agent kept worker authority")
	}
	agent.Status = model.AgentRegistered
	if _, err = runtime.Store().UpdateAgent(ctx, agent, agent.Revision); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		replayed, err := service.StartRun(ctx, goal.SessionID, projectid.ID(goal.ProjectID))
		if err != nil || replayed.RunID != parent.RunID || replayed.ParentRunID != "" {
			t.Fatalf("plan replay selected child lane instead of canonical parent: %v", err)
		}
	}
	// Hold one final revocation through Finish; temporary revocation above
	// may be observed by the live watcher, but is not a timing assertion.
	agent, err = runtime.Store().GetAgent(ctx, chosen.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	agent.Status = model.AgentDisabled
	if _, err = runtime.Store().UpdateAgent(ctx, agent, agent.Revision); err != nil {
		t.Fatal(err)
	}
	unblock()
	refused := 0
	for range 3 {
		if err := <-done; err != nil {
			if !strings.Contains(err.Error(), "REQUIRED_CONTEXT_CHANGED") {
				t.Fatal(err)
			}
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("held live identity revocation failed to quarantine the provider result")
	}
	for _, spec := range bindings {
		if spec.Validate(ctx) == nil {
			t.Fatal("closed provider attempt retained worker authority")
		}
	}
}

func TestExtremeStandardApprovedPlanNeverParallelFromUltraTier(t *testing.T) {
	run := marshal.Run{Process05Bound: true, Tier: marshal.Ultra, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "a", Mode: marshal.Governed, Worker: "codex", Files: []string{"a"}, State: marshal.Dispatched}, {PlanTaskID: "b", Mode: marshal.Governed, Worker: "claude", Files: []string{"b"}, State: marshal.Queued}}}
	if err := checkDispatchAdmission(run, run.Tasks[1], 1); err == nil || !shouldStopAfterLaunch(run, run.Tasks[1]) {
		t.Fatal("tier alone enabled parallel approved Standard plan")
	}
	bindPrivateProcess05Parallel(&run, plan.ExecutionPlan{Mode: plan.ModeStandard})
	if run.Process05Parallel {
		t.Fatal("standard plan gained parallel capability")
	}
	bindPrivateProcess05Parallel(&run, plan.ExecutionPlan{Mode: plan.ModeUltra})
	if !run.Process05Parallel || checkDispatchAdmission(run, run.Tasks[1], 1) != nil || shouldStopAfterLaunch(run, run.Tasks[1]) {
		t.Fatal("approved independent ULTRA tasks did not admit parallel")
	}
	bindPrivateProcess05Parallel(&run, plan.ExecutionPlan{Mode: plan.ModeStandard})
	if run.Process05Parallel || checkDispatchAdmission(run, run.Tasks[1], 1) == nil {
		t.Fatal("standard rebind retained stale parallel capability")
	}
}
