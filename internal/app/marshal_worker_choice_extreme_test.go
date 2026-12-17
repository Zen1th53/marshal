//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// checkedFixtureModel records model as checked in provider's fixture profile.
// strongFixtureProviders lists only the models known to be strong; claude's
// built-in worker default sonnet-5.5 is not among them, so an order for it
// would send the order's check to a real probe of the fixture CLI. This is
// what /harness verify <provider> <model> records for the model it verified.
func checkedFixtureModel(t *testing.T, r *Runtime, provider, model string) {
	t.Helper()
	profile, err := r.Store().GetHarnessProfile(t.Context(), marshalHarnessName(provider))
	if err != nil {
		t.Fatal(err)
	}
	profile.SupportedModels = append(profile.SupportedModels, model)
	if err := r.Store().SaveHarnessProfile(t.Context(), *profile); err != nil {
		t.Fatal(err)
	}
}

// A chat order may name its worker: it is built by that worker with that
// model and effort instead of going to the Marshal's provider, and the
// start is recorded with them. A worker that cannot build here, or a model
// the worker does not offer, refuses the order with the allowed values and
// saves nothing.
func TestManualOrderNamingItsWorkerIsBuiltByThatWorkerWithItsModelAndEffort(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	var mu sync.Mutex
	built := map[string]driver.Request{}
	writer := func(provider string) driver.Driver {
		return manualTestWorker{driver.Governed{Provider: provider,
			Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
				mu.Lock()
				built[provider] = req
				mu.Unlock()
				return nil, os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0o600)
			},
			Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
				return fixtureCheckRunner(ctx, "", "", "", dir, command)
			}}}
	}
	service.Drivers = map[string]driver.Driver{"codex": writer("codex"), "claude": writer("claude")}
	// v0.9.0: an order naming a worker whose CLI is not on PATH is refused;
	// put a fixture claude CLI there (the fixture drivers do the work). The
	// order checks the named worker against the CLI on PATH
	// (currentHarnessProfileForModel reads installedCLIVersion), so the
	// service reports that same version for it.
	installFixtureCLI(t, "claude", "")
	service.InstalledVersion = func(ctx context.Context, provider string) string {
		if service.Drivers[provider] == nil {
			return ""
		}
		if version := installedCLIVersion(ctx, provider); version != "" {
			return version
		}
		return "test"
	}
	strongFixtureProviders(t, r, service, "codex", "claude")
	checkedFixtureModel(t, r, "claude", "sonnet-5.5")
	// An order that names no worker goes to the Marshal's provider.
	if worker, _ := manualOrderWorker(service); worker != "codex" {
		t.Fatalf("the Marshal's provider for an order = %q", worker)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-named", IdempotencyKey: "GOAL-named"}
	order := func(provider, modelName, effort string) ManualOrder {
		return ManualOrder{Instructions: "Create order-1.txt with one line.", Files: []string{"order-1.txt"}, Provider: provider, Model: modelName, Effort: effort}
	}

	for _, refused := range []struct {
		order ManualOrder
		want  string
	}{
		{order("gemini", "", ""), "worker gemini is unknown. Edit the goal to name an installed worker"},
		{order("claude", "sonnet-9", "high"), "it offers: sonnet-5.5, opus"},
		{order("claude", "opus", "extreme"), "it knows: low, medium, high"},
	} {
		if _, err := r.ManualOrder(ctx, service, envelope, "", "RUN-named", refused.order); err == nil || !strings.Contains(err.Error(), refused.want) {
			t.Fatalf("order for %s %s %s = %v, want a refusal naming %q", refused.order.Provider, refused.order.Model, refused.order.Effort, err, refused.want)
		}
		if _, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), "RUN-named"); err == nil {
			t.Fatal("a refused order saved a run")
		}
	}

	result := placeManualOrder(t, ctx, r, service, "RUN-named", order("claude", "sonnet-5.5", "high"))
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	if task.Worker != "claude" || task.WorkerChoice == nil {
		t.Fatalf("ordered task = %+v", task)
	}
	if c := *task.WorkerChoice; c.Provider != "claude" || c.Model != "sonnet-5.5" || c.Effort != "high" || c.ModelArg != "sonnet-5.5" || c.EffortArg != "high" {
		t.Fatalf("ordered worker choice = %+v", c)
	}

	stage := "build"
	if result.SkipChecks {
		stage = "build.skip-tests"
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, stage, result.TaskID); err != nil {
		t.Fatalf("build of the order: %v", err)
	}
	mu.Lock()
	req, byClaude := built["claude"]
	_, byCodex := built["codex"]
	mu.Unlock()
	if !byClaude || byCodex {
		t.Fatalf("the order was built by claude=%t codex=%t", byClaude, byCodex)
	}
	if req.Model != "sonnet-5.5" || req.Task.Worker != "claude" || req.Task.WorkerChoice == nil || req.Task.WorkerChoice.EffortArg != "high" {
		t.Fatalf("build request model %q, task %+v", req.Model, req.Task)
	}
	// The effort reaches a real claude worker's command line.
	if args := workerEffortArgs(req.Task, []string{"-p", "brief"}); len(args) != 4 || args[0] != "--effort" || args[1] != "high" {
		t.Fatalf("worker args = %q", args)
	}
	decisions, err := service.marshalDecisionsResolved(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var started events.Event
	for _, event := range decisions {
		if event.Type == events.EventTypeMarshalTaskDispatched && event.TaskID == result.TaskID {
			started = event
		}
	}
	if started.Data["worker"] != "claude" || started.Data["model"] != "sonnet-5.5" || started.Data["effort"] != "high" {
		t.Fatalf("start record = %v", started.Data)
	}

	// An order naming only the provider takes the owner's default for it.
	second, err := r.ManualOrder(ctx, service, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-default", IdempotencyKey: "GOAL-default"}, "", "RUN-default",
		ManualOrder{Instructions: "Create order-2.txt with one line.", Files: []string{"order-2.txt"}, Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	run, err = service.Snapshot(ctx, second.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var defaulted *marshal.Task
	for i := range run.Tasks {
		if run.Tasks[i].PlanTaskID == second.TaskID {
			defaulted = &run.Tasks[i]
		}
	}
	if defaulted == nil || defaulted.Worker != "claude" || defaulted.WorkerChoice == nil || defaulted.WorkerChoice.ModelArg != "sonnet-5.5" || defaulted.WorkerChoice.EffortArg != "medium" || !defaulted.WorkerChoice.ByDefault {
		t.Fatalf("order naming only its provider = %+v", defaulted)
	}
}

func TestNativeDispatchChecksAndLaunchesTaskModelBeforeProviderDefault(t *testing.T) {
	for _, tc := range []struct {
		provider, choice, expected string
	}{
		{"agy", "gemini-4-neon medium", "gemini-4-neon-medium"},
		{"agy", "", "gemini-4-neon-high"},
		{"codex", "gpt-6.2-astra low", "gpt-6.2-astra"},
		{"codex", "", "gpt-6.2-sol"},
	} {
		t.Run(tc.provider+"/"+tc.expected, func(t *testing.T) {
			ctx, r, s, order, launches := ownerWorkerProject(t)
			if tc.provider == "agy" {
				// The builder check needs the agy CLI on PATH (v0.9.13
				// strong-model check before the build); the fixture
				// driver does the work.
				installFixtureCLI(t, "agy", "")
			}
			s.WorkerModels = fakeWorkerModels
			task := ownerWorkerTask(t, ctx, s, order.RunID, order.TaskID)
			if task.Worker != tc.provider || tc.choice != "" {
				ownerReassign(t, ctx, r, s, order.RunID, order.TaskID, strings.TrimSpace(tc.provider+" "+tc.choice))
			}
			var checked []string
			var mu sync.Mutex
			s.ModelQuotaLeft = func(provider, model string) (int, bool, bool) {
				if provider != tc.provider {
					return 0, true, true
				}
				mu.Lock()
				checked = append(checked, model)
				mu.Unlock()
				if model != tc.expected {
					return 0, true, true
				}
				return 100, true, true
			}
			if reply, err := manualStageAt(t, ctx, r, s, order.RunID, "build", order.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
				t.Fatalf("build = %q, %v", reply, err)
			}
			if models := launches.modelsOf(tc.provider); len(models) != 1 || models[0] != tc.expected {
				t.Fatalf("launch models = %v, want %s", models, tc.expected)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(checked) == 0 {
				t.Fatal("admission did not check the launched model")
			}
			for _, model := range checked {
				if model != tc.expected {
					t.Fatalf("admission checked %q, launched %q", model, tc.expected)
				}
			}
		})
	}
}
