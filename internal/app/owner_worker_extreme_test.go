//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/usage"
)

// ownerAgyQuota is agy's limits as the owner's run read them: the Claude
// and GPT group spent, the Gemini group with gemini percent left.
func ownerAgyQuota(gemini float64) usage.Quota {
	reset := time.Now().Add(96 * time.Hour)
	return usage.Quota{Provider: "agy", Known: true, AsOf: time.Now(), Windows: []usage.Window{
		{Label: "Gemini wk", LeftPercent: gemini, ResetsAt: reset},
		{Label: "Gemini 5h", LeftPercent: 100, ResetsAt: reset},
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: reset},
		{Label: "Claude and GPT 5h", LeftPercent: 40, ResetsAt: reset},
	}}
}

// ownerAgyReaders wires the limit readers the way the Board's were when the
// owner's task was moved: QuotaLeft is agy's worst window (0%, the Claude
// and GPT group), ModelQuotaLeft the group of the model asked about.
func ownerAgyReaders(s *MarshalService, q usage.Quota) {
	s.QuotaLeft = func(provider string) (int, bool) {
		if provider != "agy" {
			return 50, true
		}
		w, ok := q.Binding()
		return 100 - w.UsedShown(), ok
	}
	s.ModelQuotaLeft = func(provider, model string) (int, bool, bool) {
		if provider != "agy" {
			return 50, true, false
		}
		w, ok := q.ModelBinding(model)
		if !ok {
			return 0, false, q.HasModelSpecificWindows(model)
		}
		return 100 - w.UsedShown(), true, true
	}
}

// ownerWorkerLaunches counts the builds each provider's worker ran and
// keeps the model each launch named; calls is the review stub's call file.
type ownerWorkerLaunches struct {
	mu     sync.Mutex
	by     map[string]int
	models map[string][]string
	calls  string
}

// modelsOf is the model each launch on provider named, in order.
func (l *ownerWorkerLaunches) modelsOf(provider string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.models[provider]...)
}

func (l *ownerWorkerLaunches) of(provider string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.by[provider]
}

// ownerWorkerProject is a Manual order queued on codex, with fixture workers
// for codex, claude and agy that write the order's file, every CLI reported
// installed and checked by MARSHAL.
func ownerWorkerProject(t *testing.T) (context.Context, *Runtime, *MarshalService, ManualOrderResult, *ownerWorkerLaunches) {
	t.Helper()
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return false })
	launches := &ownerWorkerLaunches{by: map[string]int{}, models: map[string][]string{}, calls: calls}
	drivers := map[string]driver.Driver{}
	for _, name := range []string{"codex", "claude", "agy"} {
		drivers[name] = manualTestWorker{driver.Governed{Provider: name,
			Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
				launches.mu.Lock()
				launches.by[name]++
				launches.models[name] = append(launches.models[name], req.Model)
				launches.mu.Unlock()
				return nil, os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0o600)
			},
			Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
				return fixtureCheckRunner(ctx, "", "", "", dir, command)
			}}}
	}
	service.Drivers = drivers
	service.InstalledVersion = func(context.Context, string) string { return "1.0" }
	// Since v0.9.13 a named builder model is used only when its provider's
	// CLI is found; put fixture CLIs for the other two providers on PATH
	// (manualReviewStub already put codex there).
	installFixtureCLI(t, "agy", "")
	installFixtureCLI(t, "claude", "")
	strongFixtureProviders(t, r, service, "codex", "claude", "agy")
	return ctx, r, service, result, launches
}

// ownerReassign gives task to worker the way /marshal reassign does: as an
// applied run command with the operator's reason.
func ownerReassign(t *testing.T, ctx context.Context, r *Runtime, service *MarshalService, runID, taskID, worker string) {
	t.Helper()
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: runID, TargetID: taskID, ExpectedVersion: row.Revision, IdempotencyKey: "command-reassign-" + taskID}
	command, err := service.CommandRun(ctx, envelope, RunCommandInput{Operation: "reassign", TaskID: taskID, Worker: worker, Reason: "operator reassignment"})
	if err != nil || command.State != "applied" {
		t.Fatalf("reassign of %s to %s = %s (%s), %v", taskID, worker, command.State, command.Detail, err)
	}
}

func ownerWorkerTask(t *testing.T, ctx context.Context, service *MarshalService, runID, taskID string) marshal.Task {
	t.Helper()
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		t.Fatalf("task %s is not in run %s", taskID, runID)
	}
	return run.Tasks[i]
}

// The owner's case: /marshal reassign <task> agy was accepted, and the
// build then ran on claude because agy's worst window (its Claude and GPT
// group, 0%) was read as "agy is out of limit". The Gemini group the task
// would use has 36% left: the task builds on agy, nothing is moved, and the
// not-checked notice names agy.
func TestOwnerReassignedManualTaskBuildsOnAgy(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.Worker != "agy" || task.OwnerWorker != "agy" {
		t.Fatalf("after the reassignment worker=%q owner's choice=%q; want agy, agy", task.Worker, task.OwnerWorker)
	}
	var notes []string
	hooked := WithManualBuildHooks(ctx, nil, func(note string) { notes = append(notes, note) })
	reply, err := manualStageAt(t, hooked, r, service, result.RunID, "build", result.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build of the task the owner gave agy = %q, %v", reply, err)
	}
	if launches.of("agy") != 1 || launches.of("claude") != 0 || launches.of("codex") != 0 {
		t.Fatalf("builds: agy %d, claude %d, codex %d; want the one build on agy", launches.of("agy"), launches.of("claude"), launches.of("codex"))
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.Worker != "agy" {
		t.Fatalf("worker after the build = %q; the owner's choice was replaced", task.Worker)
	}
	if isProviderUnavailable("agy", time.Now()) {
		t.Fatal("agy was marked out of limit although its Gemini group has limit left")
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "builds with agy") || !strings.Contains(notes[0], "has not been checked by MARSHAL") ||
		!strings.Contains(notes[0], "type /provider check agy") || strings.Contains(notes[0], "claude") {
		t.Fatalf("not-checked notice = %q; want one notice naming agy, the provider that builds", notes)
	}
}

// When the provider the owner chose cannot run, the build is refused with
// the reason and the providers that can run it, no worker starts, and the
// task keeps the owner's worker.
func TestOwnerReassignedManualTaskIsRefusedWhenAgyCannotRun(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*MarshalService)
		reason  string
	}{
		{"out of limit", func(s *MarshalService) { ownerAgyReaders(s, ownerAgyQuota(0)) }, "agy has no limit left for gemini-4-neon-high"},
		{"not installed", func(s *MarshalService) {
			ownerAgyReaders(s, ownerAgyQuota(36))
			s.InstalledVersion = func(_ context.Context, worker string) string {
				if worker == "agy" {
					return ""
				}
				return "1.0"
			}
		}, "agy is not installed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, r, service, result, launches := ownerWorkerProject(t)
			ownerAgyReaders(service, ownerAgyQuota(36))
			ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
			tc.prepare(service)
			reply, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
			var refusal *OwnerWorkerError
			if err == nil || !errors.As(err, &refusal) {
				t.Fatalf("build = %q, %v; want the owner's-choice refusal", reply, err)
			}
			text := err.Error()
			if !strings.Contains(text, tc.reason) || !strings.Contains(text, "did not move it") {
				t.Fatalf("refusal %q does not give the reason %q", text, tc.reason)
			}
			if len(refusal.Choices) != 2 || refusal.Choices[0] != "codex" || refusal.Choices[1] != "claude" ||
				!strings.Contains(text, "/marshal reassign "+result.TaskID+" codex") || !strings.Contains(text, "claude") {
				t.Fatalf("refusal %q, choices %v; want the providers that can run the task", text, refusal.Choices)
			}
			if n := launches.of("agy") + launches.of("claude") + launches.of("codex"); n != 0 {
				t.Fatalf("%d worker(s) started for a refused build", n)
			}
			task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
			if task.Worker != "agy" || task.OwnerWorker != "agy" || task.State != marshal.Queued {
				t.Fatalf("after the refusal worker=%q owner's choice=%q state=%s; want the task unchanged on agy", task.Worker, task.OwnerWorker, task.State)
			}
		})
	}
}

// The same rule at admission, on the fixture the per-model limit tests use:
// a task the owner gave agy is refused, not moved to codex, when the model
// group it runs on is spent, and it is admitted on agy when that group has
// limit left although another group is at 0%.
func TestOwnerChosenWorkerIsNeverMovedAtAdmission(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "claude-opus-5-5-high")
	run.Tasks[0].OwnerWorker = "agy"
	before := run.Tasks[0].State
	_, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief")
	var refusal *OwnerWorkerError
	if !errors.As(err, &refusal) {
		t.Fatalf("admission = %v; want the owner's-choice refusal", err)
	}
	if run.Tasks[0].Worker != "agy" || run.Tasks[0].State != before {
		t.Fatalf("the refused task changed: worker %s state %s", run.Tasks[0].Worker, run.Tasks[0].State)
	}
	if refusal.Reason != "has no limit left for claude-opus-5-5-high" || len(refusal.Choices) != 1 || refusal.Choices[0] != "codex" {
		t.Fatalf("refusal = %+v; want the spent model and codex as the choice", refusal)
	}
	if isProviderUnavailable("agy", fx.clock()) {
		t.Fatal("a refusal marked agy as cooling")
	}

	fx, run, rev = agyRouteFixture(t, "gemini-4-argon-high")
	run.Tasks[0].OwnerWorker = "agy"
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("a Gemini task the owner gave agy was refused: %v", err)
	}
	if run.Tasks[0].Worker != "agy" {
		t.Fatalf("worker = %s; want agy", run.Tasks[0].Worker)
	}
}

// A task nobody chose a worker for, whose model on agy is not known yet
// (agy was never checked), is judged on the group Marshal runs on agy
// (Gemini), not on agy's worst window: it stays on agy at 36% and moves
// only when that group is spent.
func TestUnknownModelOnAgyUsesTheGeminiGroup(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "")
	ownerAgyReaders(fx, ownerAgyQuota(36))
	if got := fx.taskModel(t.Context(), run, run.Tasks[0], fx.clock()); got != "" {
		t.Fatalf("task model = %q; the fixture must leave it unknown", got)
	}
	fx.runtime = &Runtime{store: fx.Store}
	strongFixtureProviders(t, fx.runtime, fx, "agy", "codex")
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "agy" || isProviderUnavailable("agy", fx.clock()) {
		t.Fatalf("worker = %s; agy with Gemini at 36%% must keep the task", run.Tasks[0].Worker)
	}

	fx, run, rev = agyRouteFixture(t, "")
	ownerAgyReaders(fx, ownerAgyQuota(0))
	fx.runtime = &Runtime{store: fx.Store}
	strongFixtureProviders(t, fx.runtime, fx, "agy", "codex")
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "codex" {
		t.Fatalf("worker = %s; agy with its Gemini group spent must give the task up", run.Tasks[0].Worker)
	}
}

// The runtime's reading for the tasks stage follows the same rule: agy is
// out of limit only when the group Marshal would use on it is spent.
func TestWorkerOutOfLimitReadsTheUsedModelGroup(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	now := time.Now()
	for _, tc := range []struct {
		gemini float64
		out    bool
	}{{36, false}, {0, true}} {
		q := ownerAgyQuota(tc.gemini)
		r := &Runtime{}
		// The provider-wide figure is 0% in both cases (Claude and GPT).
		r.SetQuotaReader(func(string) (int, bool) { return 0, true })
		r.SetModelQuotaReader(func(provider, model string) (int, bool, bool) {
			if provider != "agy" {
				return 0, false, false
			}
			w, ok := q.ModelBinding(model)
			return 100 - w.UsedShown(), ok, true
		})
		if got := r.workerOutOfLimit("agy", now); got != tc.out {
			t.Fatalf("agy with Gemini at %v%% and Claude and GPT at 0%%: out of limit = %v, want %v", tc.gemini, got, tc.out)
		}
	}
}

// The tasks stage never leaves a task on a provider that is spent or that
// the owner turned off: such a task goes to the next provider that is
// neither, and a list no provider can take is refused.
func TestTasksStageNeverAssignsSpentOrExcludedProvider(t *testing.T) {
	defer func(old []string) { workerFallbackOrder = old }(workerFallbackOrder)
	workerFallbackOrder = []string{"codex", "claude", "agy"}
	enabled := func(p string) bool { return p != "claude" }
	spent := func(p, _ string) bool { return p == "codex" }
	usable := func(string) bool { return true }
	draft := MarshalDraft{Tasks: []marshal.Task{
		{PlanTaskID: "spent", Worker: "codex"},
		{PlanTaskID: "excluded", Worker: "claude"},
		{PlanTaskID: "fine", Worker: "agy"},
	}}
	moves, err := moveUnusableDraftWorkers(&draft, enabled, spent, usable)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range draft.Tasks {
		if task.Worker != "agy" {
			t.Fatalf("task %s is on %s, a provider that is spent or turned off (moves %v)", task.PlanTaskID, task.Worker, moves)
		}
	}
	if len(moves) != 2 || !strings.Contains(moves[0], "codex has no limit left") || !strings.Contains(moves[1], "claude is turned off in project settings") {
		t.Fatalf("moves = %v; want each move with its reason", moves)
	}

	// Every other provider is spent or turned off: the list is refused,
	// and no task is given to one of them.
	spent = func(p, _ string) bool { return p == "codex" || p == "agy" }
	draft = MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "only", Worker: "codex"}}}
	moves, err = moveUnusableDraftWorkers(&draft, enabled, spent, usable)
	if err == nil || len(moves) != 0 || !strings.Contains(err.Error(), "task only cannot be given to codex") || !strings.Contains(err.Error(), "codex has no limit left") {
		t.Fatalf("moves %v, err %v; want the list refused with the reason", moves, err)
	}
	draft = MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "only", Worker: "claude"}}}
	if _, err = moveUnusableDraftWorkers(&draft, enabled, spent, usable); err == nil || !strings.Contains(err.Error(), "claude is turned off in project settings") {
		t.Fatalf("err %v; want the excluded provider refused", err)
	}
}

func TestOwnerWorkerModelErrorBeatsUnrelatedSpentGroup(t *testing.T) {
	ctx, _, service, _, _ := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	task := marshal.Task{PlanTaskID: "order-1", Worker: "agy", OwnerWorker: "agy", Mode: marshal.Native}
	cause := errors.New("agy gemini-4-neon-high: provider CLI is unavailable")
	err := service.ownerWorkerRefusal(ctx, task, "", cause, marshal.DefaultSettings(), service.clock())
	if err == nil || !strings.Contains(err.Error(), "provider CLI is unavailable") || strings.Contains(err.Error(), "no limit left") {
		t.Fatalf("model selection refusal = %v", err)
	}
}
