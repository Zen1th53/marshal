package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// checkModelQuestion starts a Manual build of Antigravity whose model-a has no
// limit left while model-b has.
func checkModelQuestion(t *testing.T, task string, start func(answer *marshal.LimitAsk) (providerDispatch, error)) {
	t.Helper()
	moved := marshal.LimitAsk{Stage: "build", From: "agy", FromModel: "model-a", To: "agy", ToModel: "model-b", Answer: marshal.LimitMove}
	open, other, waits := moved, moved, moved
	open.Answer, other.ToModel, waits.Answer = "", "model-c", marshal.LimitWait
	for name, answer := range map[string]*marshal.LimitAsk{"no question yet": nil, "an open question": &open, "an answer about another model": &other, "the owner waits": &waits} {
		_, err := start(answer)
		stopped, asks := errors.AsType[*LimitAskError](err)
		if !asks {
			t.Errorf("%s: %v; want the question", name, err)
			continue
		}
		if a := stopped.Ask; a.From != "agy" || a.FromModel != "model-a" || a.To != "agy" || a.ToModel != "model-b" || a.Stage != "build" {
			t.Errorf("%s: asks %+v", name, a)
		}
		if !strings.Contains(err.Error(), "Antigravity has no limit left for model-a. Nothing was moved: the build of "+task) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, err := start(&moved); err != nil || got.model != "model-b" {
		t.Errorf("after the owner's yes: %q, %v", got.model, err)
	}
}

// A final check whose checker has no limit left asks in Manual and moves in
// Auto. The answer holds only for the checker that was named.
func TestFinalCheckAtTheLimit(t *testing.T) {
	r, _ := verifierProviderFixture(t, "claude", "codex")
	for _, p := range MarshalProviders() {
		providerHealth.Clear(p)
		t.Cleanup(func() { providerHealth.Clear(p) })
	}
	run := marshal.Run{Tasks: []marshal.Task{{Worker: "codex"}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	if provider, _, err := r.independentVerifierChoice(run); err != nil || provider != "claude" {
		t.Fatalf("without a limit: %q, %v", provider, err)
	}
	providerHealth.Mark("claude", "You've hit your usage limit. Resets in 3h", time.Now().Add(3*time.Hour))
	for name, answer := range map[string]*marshal.LimitAsk{
		"no question yet":    nil,
		"open":               {Stage: "check", From: "claude", To: "codex"},
		"the owner waits":    {Stage: "check", From: "claude", To: "codex", Answer: marshal.LimitWait},
		"it cannot any more": {Stage: "check", From: "claude", To: "opencode", Answer: marshal.LimitMove},
	} {
		run.LimitAsk = answer
		provider, _, err := r.independentVerifierChoice(run)
		stopped, asks := errors.AsType[*LimitAskError](err)
		if !asks || provider != "" {
			t.Errorf("%s: %q, %v; want the question", name, provider, err)
			continue
		}
		if a := stopped.Ask; a.Stage != "check" || a.From != "claude" || a.To != "codex" || time.Until(a.ResetAt) < 2*time.Hour {
			t.Errorf("%s: asks %+v", name, a)
		}
	}
	run.LimitAsk = &marshal.LimitAsk{Stage: "check", From: "claude", To: "codex", Answer: marshal.LimitMove}
	if provider, _, err := r.independentVerifierChoice(run); err != nil || provider != "codex" {
		t.Errorf("after the owner's yes: %q, %v", provider, err)
	}
	run.Settings.WorkMode, run.LimitAsk = marshal.WorkModeAuto, nil
	if provider, _, err := r.independentVerifierChoice(run); err != nil || provider != "codex" {
		t.Errorf("in Auto: %q, %v", provider, err)
	}
}
