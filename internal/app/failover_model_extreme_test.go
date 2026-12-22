//go:build !governed

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/usage"
)

// liveAgyQuota is agy's limits as the live workstation run read them: the
// Claude and GPT family spent for the week, the Gemini families untouched.
func liveAgyQuota() usage.Quota {
	reset := time.Now().Add(96 * time.Hour)
	return usage.Quota{Provider: "agy", Known: true, AsOf: time.Now(), Windows: []usage.Window{
		{Label: "Gemini wk", LeftPercent: 100, ResetsAt: reset},
		{Label: "Gemini 5h", LeftPercent: 100, ResetsAt: reset},
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: reset},
		{Label: "Claude and GPT 5h", LeftPercent: 40, ResetsAt: reset},
		{Label: "Gemini 4 Argon wk", LeftPercent: 99, ResetsAt: reset},
	}}
}

// agyRouteFixture is a one-task run whose task runs on agy with model.
func agyRouteFixture(t *testing.T, model string) (*MarshalService, marshal.Run, int64) {
	t.Helper()
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	fx, _ := marshalFixture(t, 1)
	m := fx.Model.(marshalFakeModel)
	m.draft.Plan.Routes = map[string]plan.Route{"a": {Provider: "agy", Model: model}}
	fx.Model = m
	startIntegrityRun(t, fx, marshal.Budget{})
	run, rev, _ := fx.load(t.Context(), "run")
	run.Tasks[0].Worker = "agy"
	run.Tasks[0].Mode = marshal.Governed
	if err := fx.save(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
	run, rev, _ = fx.load(t.Context(), "run")
	fx.GovernedDrivers = map[string]driver.Driver{
		"agy":   &extremeMockDriver{mode: marshal.Governed},
		"codex": &extremeMockDriver{mode: marshal.Governed},
	}
	fx.Drivers = fx.GovernedDrivers
	q := liveAgyQuota()
	fx.QuotaLeft = func(provider string) (int, bool) {
		if provider != "agy" {
			return 50, true
		}
		w, _ := q.Binding()
		return 100 - w.UsedShown(), true
	}
	fx.ModelQuotaLeft = func(provider, model string) (int, bool, bool) {
		if provider != "agy" {
			return 50, true, false
		}
		w, ok := q.ModelBinding(model)
		if !ok {
			return 0, false, q.HasModelSpecificWindows(model)
		}
		return 100 - w.UsedShown(), true, true
	}
	return fx, run, rev
}

// The live case: agy's Claude and GPT family is spent, its Gemini families
// are not. A task that runs on Gemini stays on agy; before, agy's worst
// window (0%) kept every agy task waiting or moved it.
func TestAdmissionKeepsGeminiTaskOnAgyWhenClaudeFamilyIsOut(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "gemini-4-argon-high")
	if got := fx.dispatchModel(t.Context(), run, run.Tasks[0], run.Settings, fx.clock()).model; got != "gemini-4-argon-high" {
		t.Fatalf("task model = %q; want the plan's route model", got)
	}
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "agy" || run.Tasks[0].State == marshal.Reassigned {
		t.Fatalf("a Gemini task left agy: worker %s state %s", run.Tasks[0].Worker, run.Tasks[0].State)
	}
	if isProviderUnavailable("agy", fx.clock()) {
		t.Fatal("agy is marked cooling although the Gemini family has limit left")
	}
}

// The provider-level rule is what the bug was: without the per-model hook,
// the same task is moved off agy.
func TestAdmissionWithoutModelLimitsKeepsProviderRule(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "gemini-4-argon-high")
	fx.ModelQuotaLeft = nil
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "codex" {
		t.Fatalf("worker = %s; the provider-level rule moves it to codex", run.Tasks[0].Worker)
	}
}

// A task whose model is in the spent family is still kept off agy: it moves
// to a provider with limit left, and agy stays usable for Gemini.
func TestAdmissionMovesClaudeTaskOffAgyWhenItsFamilyIsOut(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "claude-opus-5-5-high")
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "codex" || run.Tasks[0].State != marshal.Reassigned {
		t.Fatalf("a Claude task on a spent family stayed: worker %s state %s", run.Tasks[0].Worker, run.Tasks[0].State)
	}
	now := fx.clock()
	if !modelLimited("agy", "claude-opus-5-5-high", now) {
		t.Fatal("the spent model is not kept out of use")
	}
	if isProviderUnavailable("agy", now) {
		t.Fatal("agy as a whole is marked cooling for one spent family")
	}
}

// With no other provider able to take it, a task whose family is out is
// refused, not launched on the spent model.
func TestAdmissionRefusesClaudeTaskWhenNoProviderIsLeft(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "claude-opus-5-5-high")
	fx.GovernedDrivers = map[string]driver.Driver{"agy": &extremeMockDriver{mode: marshal.Governed}}
	fx.Drivers = fx.GovernedDrivers
	_, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief")
	if err == nil {
		t.Fatal("a task on a spent family was admitted with no provider left")
	}
	if run.Tasks[0].Worker != "agy" {
		t.Fatalf("worker = %s", run.Tasks[0].Worker)
	}
}

// A model no agy family covers keeps the provider-level rule.
func TestAdmissionUnplacedModelKeepsProviderRule(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "mystery-model")
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "codex" {
		t.Fatalf("worker = %s; an unplaced model reads the provider's worst window", run.Tasks[0].Worker)
	}
}

func TestAdmissionDoesNotUseAnotherFamilysQuotaAfterReset(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "gemini-4-argon-high")
	fx.ModelQuotaLeft = func(string, string) (int, bool, bool) { return 0, false, true }
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatal(err)
	}
	if run.Tasks[0].Worker != "agy" {
		t.Fatalf("worker = %s; another family's quota forced failover", run.Tasks[0].Worker)
	}
}

func TestCodexModelBucketSwitchKeepsInfrastructureCooldown(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	now := time.Now()
	var switched []string
	service, jobs := codexHomeService(t, true, &switched)
	t.Setenv("CODEX_HOME", jobs[0].Home)
	recordSwitch := service.setCodexHome
	service.setCodexHome = func(home string) {
		setProcessCodexHome(home)
		recordSwitch(home)
	}
	const model = "gpt-5.3-codex-spark"
	a, b := codexHomeQuota(jobs[0].Label, 70, now), codexHomeQuota(jobs[1].Label, 0, now)
	b.Plan = "Plus"
	a.Windows = append(a.Windows, usage.Window{LimitID: "spark", LimitModel: model, LeftPercent: 0, ResetsAt: now.Add(time.Hour)})
	b.Windows = append(b.Windows, usage.Window{LimitID: "spark", LimitModel: model, LeftPercent: 53, ResetsAt: now.Add(time.Hour)})
	service.publishQuota(0, jobs[0], a, now)
	service.publishQuota(1, jobs[1], b, now)
	providerHealth.Mark("codex", "infrastructure failure (timeout)", now.Add(time.Hour))
	markProviderUnavailable("codex", now.Add(2*time.Hour))
	markModelLimited("codex", model, "account limit", now.Add(time.Hour))

	r := &Runtime{}
	r.pollingService.Store(service)
	ms := &MarshalService{runtime: r, ModelQuotaLeft: func(provider, model string) (int, bool, bool) {
		q, _ := usage.DispatchQuota(service.Quotas(), provider)
		left, known := codexHomeLeft(q, model, now)
		return left, known, q.HasModelSpecificWindows(model)
	}}
	if !ms.markKnownEmptyFor("codex", model, now) || service.CodexHomeLabel() != jobs[0].Label {
		t.Fatal("the spent account was left without the owner's answer")
	}
	card, ok := service.CodexSwitchCard()
	if !ok || card.Model != model || card.Account.Left != 0 || card.Candidate.Left != 53 {
		t.Fatalf("card = %+v, %v", card, ok)
	}
	if _, err := service.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchHome); err != nil {
		t.Fatal(err)
	}
	if ms.markKnownEmptyFor("codex", model, now) {
		t.Fatal("Auto still sees the spent account’s model quota")
	}
	if !r.workerOutOfLimitFor("codex", model, now) {
		t.Fatal("switch bypassed the infrastructure cooldown")
	}
	if got := service.CodexHomeLabel(); got != jobs[1].Label || modelLimited("codex", model, now) {
		t.Fatalf("model quota did not switch or old cooldown survived: active=%s", got)
	}
	if reason, cooling := providerHealth.Cooling("codex", now); !cooling || reason != "infrastructure failure (timeout)" {
		t.Fatalf("provider cooldown = %q, %v", reason, cooling)
	}
	if notes := service.CodexHomeNotes(); len(notes) != 2 || !strings.Contains(notes[0], model) {
		t.Fatalf("model switch Activity = %q", notes)
	}
	// New readings of the main bucket must not immediately undo this model switch.
	a.ReadAt = now.Add(time.Second)
	service.publishQuota(0, jobs[0], a, a.ReadAt)
	if got := service.CodexHomeLabel(); got != jobs[1].Label {
		t.Fatalf("main bucket undid model switch: %s", got)
	}
	if card, ok := service.CodexSwitchCard(); ok {
		t.Fatalf("main bucket asked to undo the model switch: %+v", card)
	}
}
