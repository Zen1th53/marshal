package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// fakeWorkerModels stands for the installed CLIs: what each provider offers.
// No provider is started.
func fakeWorkerModels(_ context.Context, provider string) (providers.Catalog, error) {
	efforts := []string{"low", "medium", "high"}
	switch provider {
	case "worker", "test-harness", "codex":
		return providers.Catalog{Default: "gpt-6.2-sol", Models: []providers.Model{
			{ID: "gpt-6.2-sol", Name: "GPT 6.2 Sol", Efforts: efforts, Default: true},
			{ID: "gpt-6.2-astra", Name: "GPT 6.2 Astra", Efforts: []string{"low", "medium"}},
		}}, nil
	case "claude":
		return providers.Catalog{Models: []providers.Model{
			{ID: "sonnet-5.5", Name: "sonnet-5.5", Efforts: efforts},
			{ID: "opus", Name: "opus", Efforts: efforts},
			{ID: "sonnet", Name: "sonnet", Efforts: efforts},
		}}, nil
	case "agy":
		// agy's model names carry the effort.
		return providers.Catalog{Models: []providers.Model{
			{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"},
			{ID: "gemini-4-neon-medium", Name: "Gemini 4 Neon (Medium)"},
			{ID: "gemini-4-hydrogen-high", Name: "Gemini 4 Hydrogen (High)"},
		}}, nil
	case "opencode":
		return providers.Catalog{Models: []providers.Model{
			{ID: "ollama/qwen3:latest", Name: "ollama/qwen3:latest"},
			{ID: "openai/gpt-6.2-sol", Name: "openai/gpt-6.2-sol"},
			{ID: "openai/gpt-6.2-astra", Name: "openai/gpt-6.2-astra"},
		}}, nil
	}
	return providers.Catalog{}, providers.ErrUnknownProvider
}

// A model the provider does not offer, or an effort it does not know, is
// refused with the allowed values; nothing is guessed.
func TestWorkerChoiceUnknownModelOrEffortIsRefusedWithAllowedValues(t *testing.T) {
	ctx := context.Background()
	s := &MarshalService{WorkerModels: fakeWorkerModels}

	for _, tc := range []struct {
		provider, model, effort string
		modelArg, effortArg     string
	}{
		{"codex", "gpt-6.2-sol", "high", "gpt-6.2-sol", "high"},
		{"codex", "gpt-6.2-astra", "", "gpt-6.2-astra", ""},
		{"codex", "GPT 6.2 Sol", "", "gpt-6.2-sol", ""},
		{"codex", "", "low", "gpt-6.2-sol", "low"},
		{"claude", "opus", "MEDIUM", "opus", "medium"},
		// agy names the effort inside the model: the two name one model.
		{"agy", "gemini-4-neon", "high", "gemini-4-neon-high", ""},
		{"antigravity", "gemini-4-neon-medium", "", "gemini-4-neon-medium", ""},
		{"opencode", "ollama/qwen3:latest", "", "ollama/qwen3:latest", ""},
	} {
		choice, err := s.ResolveWorkerChoice(ctx, tc.provider, tc.model, tc.effort)
		if err != nil || choice == nil {
			t.Fatalf("%s %s %s refused: %v", tc.provider, tc.model, tc.effort, err)
		}
		if choice.ModelArg != tc.modelArg || choice.EffortArg != tc.effortArg || choice.Provider != marshal.WorkerProviderID(tc.provider) || choice.Model != tc.model || choice.Effort != strings.ToLower(tc.effort) || choice.ByDefault {
			t.Fatalf("%s %s %s resolved to %+v", tc.provider, tc.model, tc.effort, *choice)
		}
	}
	if choice, err := s.ResolveWorkerChoice(ctx, "codex", "", ""); err != nil || choice != nil {
		t.Fatalf("no model and no effort = %+v, %v", choice, err)
	}

	for _, tc := range []struct {
		provider, model, effort string
		want                    []string
	}{
		{"codex", "gpt-9", "", []string{`codex does not offer model "gpt-9"`, "it offers: gpt-6.2-sol, gpt-6.2-astra"}},
		{"codex", "gpt-9", "high", []string{`codex does not offer model "gpt-9"`, "gpt-6.2-sol, gpt-6.2-astra"}},
		{"codex", "gpt-6.2-astra", "high", []string{`codex gpt-6.2-astra does not know effort "high"`, "it knows: low, medium"}},
		{"codex", "", "extreme", []string{`codex gpt-6.2-sol does not know effort "extreme"`, "it knows: low, medium, high"}},
		{"claude", "sonnet-9", "medium", []string{`claude does not offer model "sonnet-9"`, "it offers: sonnet-5.5, opus"}},
		{"agy", "gemini-4-neon", "low", []string{`agy does not offer model "gemini-4-neon"`, "gemini-4-neon-high"}},
		{"opencode", "ollama/qwen3:latest", "high", []string{"opencode ollama/qwen3:latest has no effort setting", `effort "high" was not set`}},
		{"opencode", "gpt-6.2-sol", "", []string{`opencode does not offer model "gpt-6.2-sol"`, "it offers: ollama/qwen3:latest"}},
	} {
		choice, err := s.ResolveWorkerChoice(ctx, tc.provider, tc.model, tc.effort)
		if err == nil || choice != nil || !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("%s %s %s accepted: %+v, %v", tc.provider, tc.model, tc.effort, choice, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s %s %s refusal %q lacks %q", tc.provider, tc.model, tc.effort, err, want)
			}
		}
	}

	// A provider that cannot be asked is not assumed to offer the model.
	deaf := &MarshalService{}
	if choice, err := deaf.ResolveWorkerChoice(ctx, "codex", "gpt-6.2-sol", ""); err == nil || choice != nil || !errors.Is(err, model.ErrUnavailable) || !strings.Contains(err.Error(), "gpt-6.2-sol was not set") {
		t.Fatalf("unlisted provider accepted a model: %+v, %v", choice, err)
	}
}

// The per-provider defaults come from the owner's settings and fill what he
// leaves out when he names a worker; OpenCode has none until chosen.
func TestWorkerDefaultsComeFromSettingsWhenTheOwnerNamesAWorker(t *testing.T) {
	ctx := context.Background()
	s := &MarshalService{WorkerModels: fakeWorkerModels}

	for provider, want := range map[string][4]string{
		"codex":  {"gpt-6.2-sol", "medium", "gpt-6.2-sol", "medium"},
		"claude": {"sonnet-5.5", "medium", "sonnet-5.5", "medium"},
		"agy":    {"gemini-4-neon", "high", "gemini-4-neon-high", ""},
	} {
		choice, err := s.ownerWorkerChoice(ctx, provider, "", "")
		if err != nil || choice == nil {
			t.Fatalf("%s default: %+v, %v", provider, choice, err)
		}
		if got := [4]string{choice.Model, choice.Effort, choice.ModelArg, choice.EffortArg}; got != want || !choice.ByDefault || choice.Provider != provider {
			t.Fatalf("%s default = %+v, want %v", provider, *choice, want)
		}
	}
	// OpenCode has no default until the owner chooses one.
	if choice, err := s.ownerWorkerChoice(ctx, "opencode", "", ""); err != nil || choice != nil {
		t.Fatalf("opencode default before the owner chose = %+v, %v", choice, err)
	}
	settings := marshal.DefaultSettings()
	if err := settings.SetWorkerDefaultModel("opencode", "ollama/qwen3:latest"); err != nil {
		t.Fatal(err)
	}
	if choice := s.defaultWorkerChoice(ctx, settings, "opencode"); choice == nil || choice.ModelArg != "ollama/qwen3:latest" || choice.EffortArg != "" || !choice.ByDefault {
		t.Fatalf("opencode default after the owner chose = %+v", choice)
	}
	// The owner's own setting replaces the built-in default.
	if err := settings.SetWorkerDefaultModel("codex", "gpt-6.2-astra"); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetWorkerDefaultEffort("codex", "low"); err != nil {
		t.Fatal(err)
	}
	if choice := s.defaultWorkerChoice(ctx, settings, "codex"); choice == nil || choice.ModelArg != "gpt-6.2-astra" || choice.EffortArg != "low" {
		t.Fatalf("codex default from the owner's settings = %+v", choice)
	}
	// none names no default at all.
	if err := settings.SetWorkerDefaultModel("codex", "none"); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetWorkerDefaultEffort("codex", "none"); err != nil {
		t.Fatal(err)
	}
	if choice := s.defaultWorkerChoice(ctx, settings, "codex"); choice != nil {
		t.Fatalf("codex default set to none = %+v", choice)
	}

	// A named model takes the default effort when the model offers it, and
	// keeps only the model when it does not.
	if choice, err := s.ownerWorkerChoice(ctx, "codex", "gpt-6.2-astra", ""); err != nil || choice == nil || choice.ModelArg != "gpt-6.2-astra" || choice.EffortArg != "medium" || choice.Effort != "medium" || choice.ByDefault {
		t.Fatalf("named model with the default effort = %+v, %v", choice, err)
	}
	if choice, err := s.ownerWorkerChoice(ctx, "agy", "gemini-4-hydrogen-high", ""); err != nil || choice == nil || choice.ModelArg != "gemini-4-hydrogen-high" || choice.EffortArg != "" || choice.Effort != "" {
		t.Fatalf("named model whose provider has no such effort = %+v, %v", choice, err)
	}
	// What the owner named is still refused when the provider does not offer it.
	if _, err := s.ownerWorkerChoice(ctx, "codex", "gpt-9", ""); err == nil || !strings.Contains(err.Error(), "it offers: gpt-6.2-sol, gpt-6.2-astra") {
		t.Fatalf("unknown named model = %v", err)
	}

	// A default the installed CLI does not offer is not passed: only the
	// part it offers applies, and nothing when it cannot be asked.
	aliases := &MarshalService{WorkerModels: func(context.Context, string) (providers.Catalog, error) {
		return providers.Catalog{Models: []providers.Model{{ID: "sonnet", Efforts: []string{"low", "medium", "high"}}, {ID: "opus", Efforts: []string{"low", "medium", "high"}}}}, nil
	}}
	if choice, err := aliases.ownerWorkerChoice(ctx, "claude", "", ""); err != nil || choice == nil || choice.ModelArg != "" || choice.Model != "" || choice.EffortArg != "medium" || !choice.ByDefault {
		t.Fatalf("default whose model is not offered = %+v, %v", choice, err)
	}
	if choice, err := (&MarshalService{}).ownerWorkerChoice(ctx, "codex", "", ""); err != nil || choice != nil {
		t.Fatalf("default with no way to ask the provider = %+v, %v", choice, err)
	}
}

// The effort reaches the provider's command line in the provider's own
// words; a model name that carries the effort adds nothing.
func TestWorkerEffortArgsUseTheProvidersOwnWords(t *testing.T) {
	task := func(worker, effortArg string) marshal.Task {
		return marshal.Task{Worker: worker, WorkerChoice: &marshal.WorkerChoice{Provider: worker, Model: "m", Effort: "high", ModelArg: "m", EffortArg: effortArg}}
	}
	claude := workerEffortArgs(task("claude", "high"), []string{"-p", "--model", "m", "brief"})
	if !slices.Equal(claude, []string{"--effort", "high", "-p", "--model", "m", "brief"}) {
		t.Fatalf("claude args = %q", claude)
	}
	codex := workerEffortArgs(task("codex", "high"), []string{"exec", "--json", "--model", "m", "brief"})
	if !slices.Equal(codex, []string{"exec", "-c", `model_reasoning_effort="high"`, "--json", "--model", "m", "brief"}) {
		t.Fatalf("codex args = %q", codex)
	}
	agy := []string{"-p", "brief", "--model", "gemini-4-neon-high"}
	if got := workerEffortArgs(task("agy", ""), agy); !slices.Equal(got, agy) {
		t.Fatalf("agy args = %q", got)
	}
	// No choice, or a choice made for another worker, changes nothing.
	plain := []string{"exec", "brief"}
	if got := workerEffortArgs(marshal.Task{Worker: "codex"}, plain); !slices.Equal(got, plain) {
		t.Fatalf("args without a choice = %q", got)
	}
	moved := task("claude", "high")
	moved.Worker = "codex"
	if got := workerEffortArgs(moved, plain); !slices.Equal(got, plain) {
		t.Fatalf("args with another worker's choice = %q", got)
	}
}

// nativeEscalatedFixture is a run whose one native task is stuck, with
// codex and opencode workers wired and the fake provider catalogues.
func nativeEscalatedFixture(t *testing.T) *MarshalService {
	t.Helper()
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Tasks[0].Mode = marshal.Native
	run.Tasks[0].State = marshal.Escalated
	run.Tasks[0].EscalationReason = "worker rework limit reached"
	run.Tasks[0].ReturnsByAgent = map[string]int{run.Tasks[0].Worker: 4}
	if err = s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	idle := func(context.Context, driver.Request) ([]marshal.CommandRecord, error) { return nil, nil }
	s.Drivers["codex"] = manualTestWorker{driver.Governed{Provider: "codex", Run: idle}}
	s.Drivers["opencode"] = manualTestWorker{driver.Governed{Provider: "opencode", Run: idle}}
	s.WorkerModels = fakeWorkerModels
	return s
}

// /marshal reassign <task> <provider> [model] [effort] reaches the service
// as one worker string: the task moves to the provider with that model and
// effort, the record names them, and an unknown model or effort is refused
// with the allowed values before anything changes.
func TestReassignByOperatorSetsProviderModelAndEffort(t *testing.T) {
	ctx := context.Background()
	s := nativeEscalatedFixture(t)
	before, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	planned := before.Tasks[0].Worker

	for spec, want := range map[string]string{
		"codex gpt-9 high":         "it offers: gpt-6.2-sol, gpt-6.2-astra",
		"codex gpt-6.2-astra high": "it knows: low, medium",
		"codex gpt-6.2-sol high x": "<provider> [model] [effort]",
	} {
		err := s.ReassignByOperator(ctx, "run", "a", spec, "owner")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("reassign to %q = %v, want a refusal naming %q", spec, err, want)
		}
		run, _, loadErr := s.load(ctx, "run")
		if loadErr != nil || run.Tasks[0].State != marshal.Escalated || run.Tasks[0].Worker != planned || run.Tasks[0].WorkerChoice != nil {
			t.Fatalf("refused reassignment to %q changed the task: %+v %v", spec, run.Tasks[0], loadErr)
		}
	}

	if err := s.ReassignByOperator(ctx, "run", "a", "codex gpt-6.2-sol high", "owner"); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	if task.Worker != "codex" || task.State != marshal.Reassigned || task.WorkerChoice == nil {
		t.Fatalf("task after reassign = %+v", task)
	}
	if c := *task.WorkerChoice; c.Provider != "codex" || c.Model != "gpt-6.2-sol" || c.Effort != "high" || c.ModelArg != "gpt-6.2-sol" || c.EffortArg != "high" || c.ByDefault {
		t.Fatalf("worker choice = %+v", c)
	}
	if modelName, effort := task.WorkerModelEffort(); modelName != "gpt-6.2-sol" || effort != "high" {
		t.Fatalf("task shows %q %q", modelName, effort)
	}
	decisions, err := s.marshalDecisionsResolved(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	var recorded events.Event
	for _, event := range decisions {
		if event.Type == events.EventTypeMarshalTaskReassigned && event.TaskID == "a" {
			recorded = event
		}
	}
	if recorded.Data["worker"] != "codex" || recorded.Data["model"] != "gpt-6.2-sol" || recorded.Data["effort"] != "high" || recorded.Data["previous_worker"] != planned {
		t.Fatalf("reassign record = %v", recorded.Data)
	}

	// The same worker with another model or effort is a change; the same
	// choice again, or the worker alone, is not.
	if err := s.ReassignByOperator(ctx, "run", "a", "codex gpt-6.2-astra low", "owner"); err != nil {
		t.Fatalf("same worker, other model: %v", err)
	}
	for _, same := range []string{"codex gpt-6.2-astra low", "codex"} {
		if err := s.ReassignByOperator(ctx, "run", "a", same, "owner"); err == nil || !strings.Contains(err.Error(), "same harness") {
			t.Fatalf("reassign to the unchanged %q = %v", same, err)
		}
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Tasks[0].WorkerChoice == nil || run.Tasks[0].WorkerChoice.ModelArg != "gpt-6.2-astra" || run.Tasks[0].WorkerChoice.EffortArg != "low" {
		t.Fatalf("task after the model change = %+v %v", run.Tasks[0], err)
	}

	// A worker named alone takes the owner's default for it; OpenCode has
	// none until chosen, so its own model runs.
	if err := s.ReassignByOperator(ctx, "run", "a", "opencode", "owner"); err != nil {
		t.Fatal(err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Tasks[0].Worker != "opencode" || run.Tasks[0].WorkerChoice != nil {
		t.Fatalf("task on opencode = %+v %v", run.Tasks[0], err)
	}
	if err := s.ReassignByOperator(ctx, "run", "a", "codex", "owner"); err != nil {
		t.Fatal(err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Tasks[0].WorkerChoice == nil {
		t.Fatalf("task back on codex = %+v %v", run.Tasks[0], err)
	}
	if c := *run.Tasks[0].WorkerChoice; c.ModelArg != "gpt-6.2-sol" || c.EffortArg != "medium" || !c.ByDefault {
		t.Fatalf("codex default choice = %+v", c)
	}
}

func TestWorkerChoiceClaudeSonnetAndAgyModelOnlyDefaults(t *testing.T) {
	service := &MarshalService{WorkerModels: func(ctx context.Context, provider string) (providers.Catalog, error) {
		if provider == "claude" {
			return providers.Catalog{Models: []providers.Model{{ID: "sonnet", Efforts: []string{"medium", "high"}}}}, nil
		}
		return fakeWorkerModels(ctx, provider)
	}}
	claude, err := service.ownerWorkerChoice(t.Context(), "claude", "sonnet-5.5", "")
	if err != nil || claude == nil || claude.Model != "sonnet-5.5" || claude.ModelArg != "claude-sonnet-5-5" || claude.EffortArg != "medium" {
		t.Fatalf("Claude model-only choice = %+v, %v", claude, err)
	}
	exact, err := service.ownerWorkerChoice(t.Context(), "claude", "claude-sonnet-5-5", "")
	if err != nil || exact == nil || exact.ModelArg != "claude-sonnet-5-5" {
		t.Fatalf("Claude full ID choice = %+v, %v", exact, err)
	}
	alias, err := service.ownerWorkerChoice(t.Context(), "claude", "sonnet", "")
	if err != nil || alias == nil || alias.ModelArg != "sonnet" {
		t.Fatalf("Claude alias choice = %+v, %v", alias, err)
	}
	agy, err := service.ownerWorkerChoice(t.Context(), "agy", "gemini-4-neon", "")
	if err != nil || agy == nil || agy.ModelArg != "gemini-4-neon-high" || agy.Effort != "high" || agy.EffortArg != "" {
		t.Fatalf("agy model-only choice = %+v, %v", agy, err)
	}
}

func TestManualOrderAcceptsAgyWorker(t *testing.T) {
	ctx, r, service := manualOrderRuntime(t)
	service.Drivers["agy"] = manualTestWorker{driver.Governed{Provider: "agy"}}
	service.WorkerModels = fakeWorkerModels
	order := manualOrderFor("order-1")
	order.Provider, order.Model, order.Effort = "agy", "gemini-4-neon", "high"
	choice, err := service.manualOrderChoice(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	order.worker = choice
	draft, _, err := r.manualOrderDraft(ctx, service, model.GoalContract{}, order, nil)
	if err != nil {
		t.Fatal(err)
	}
	task := draft.Tasks[0]
	if task.Mode != marshal.Native || task.Worker != "agy" || task.OwnerWorker != "agy" || task.WorkerChoice == nil || task.WorkerChoice.ModelArg != "gemini-4-neon-high" {
		t.Fatalf("AGY order assignment = %+v, choice = %+v", task, task.WorkerChoice)
	}
}

func TestEffortOnlyOrderKeepsValidatedCLIDefaultModel(t *testing.T) {
	s := &MarshalService{
		Drivers: map[string]driver.Driver{"codex": manualTestWorker{}},
		WorkerModels: func(context.Context, string) (providers.Catalog, error) {
			return providers.Catalog{Default: "cli-default", Models: []providers.Model{
				{ID: "cli-default", Efforts: []string{"high"}},
				{ID: "gpt-6.2-sol", Efforts: []string{"medium"}},
			}}, nil
		},
	}
	ctx := t.Context()
	choice, err := s.manualOrderChoice(ctx, ManualOrder{Provider: "codex", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	task := marshal.Task{Worker: "codex", Mode: marshal.Native, WorkerChoice: choice}
	if got := s.dispatchWorkerChoice(ctx, marshal.DefaultSettings(), task); got == nil || got.ModelArg != "cli-default" || got.EffortArg != "high" {
		t.Fatalf("dispatch choice = %+v", got)
	}
}

// The fixture supplies evidence, but the real builder gate must still
// reject an automatic choice when only an advice model is available.
func TestStrongFixtureRejectsWeakBuilder(t *testing.T) {
	ctx, _, s := manualOrderRuntime(t)
	s.WorkerModels = func(context.Context, string) (providers.Catalog, error) {
		return providers.Catalog{Models: []providers.Model{{ID: "gpt-5-mini"}}}, nil
	}
	id, err := s.selectRoleModel(ctx, marshal.DefaultSettings(), "builder", "worker", "", "", nil)
	if id != "" || !errors.Is(err, model.ErrUnavailable) || !strings.Contains(err.Error(), "mini tier") {
		t.Fatalf("weak builder = %q, %v", id, err)
	}
}

func TestNamedReviewerCanUseWeakAvailableModel(t *testing.T) {
	ctx, _, s := manualOrderRuntime(t)
	s.WorkerModels = func(context.Context, string) (providers.Catalog, error) {
		return providers.Catalog{Models: []providers.Model{{ID: "gpt-5-mini"}}}, nil
	}
	ctx = WithManualReviewProvider(context.WithValue(ctx, requestedReviewKey{}, true), "worker")
	id, err := s.catalogRoleModel(ctx, marshal.DefaultSettings(), "primary reviewer", "worker", "", "", nil)
	if err != nil || id != "gpt-5-mini" || !strings.Contains(RoleModelWarning("reviewer", "worker", id), "mini tier") {
		t.Fatalf("%q %v", id, err)
	}
	if _, err := s.catalogRoleModel(ctx, marshal.DefaultSettings(), "primary reviewer", "worker", "", "", []string{}); err == nil {
		t.Fatal("unavailable model admitted")
	}
}
