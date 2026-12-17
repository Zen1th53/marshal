package startup_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestStartupUsesSharedReadiness(t *testing.T) {
	root, p := plannerProject(t, "codex", "codex")
	r := startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{}, false)
	if !r.PlannerRunnable || r.Blocker != "" || r.SetupPending {
		t.Fatalf("%+v", r)
	}
	env := healthyEnv(root)
	env.Readiness = &r
	a := startup.Assess(context.Background(), p, env)
	c, ok := a.Check("execution.readiness")
	if !ok || c.Summary != r.Guarantee || c.Status != startup.StatusReady || !a.ExecutionPermitted() {
		t.Fatalf("%+v", a)
	}
	r = marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": {Installed: true}}, marshal.ReviewPolicy{})
	a = startup.Assess(t.Context(), p, env)
	c, ok = a.Check("execution.readiness")
	if !ok || c.Summary != r.Blocker || !strings.Contains(c.Summary, "codex login") || a.Phase == startup.PhaseReady || a.ExecutionPermitted() {
		t.Fatalf("signed out: %+v", a)
	}
}

// A fresh, matching conversation proves activity. Unknown sign-in is runnable even without it.
func TestPlannerWorkingAsMarshalIsNotUnchecked(t *testing.T) {
	setup := func(t *testing.T, binding string, age time.Duration) (string, *fakeProber) {
		root, p := plannerProject(t, "claude", "claude")
		dir := filepath.Join(root, statepath.DirName)
		if binding != "" {
			path := filepath.Join(dir, "tmux-chat.json")
			if err := os.WriteFile(path, []byte(binding), 0600); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(-age)
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
		return root, p
	}
	policy := marshal.ReviewPolicy{}
	root, p := setup(t, `{"provider":"claude","session_id":"conv-1"}`, time.Minute)
	if r := startup.ObserveReadiness(context.Background(), p, root, policy, false); !startup.MarshalChatAnswered(root, "claude", time.Now()) || !r.PlannerRunnable || r.SetupPending || r.Blocker != "" {
		t.Fatalf("working Marshal reported unchecked: %+v", r)
	}
	for name, c := range map[string]struct {
		binding string
		age     time.Duration
	}{
		"no conversation":  {`{"provider":"claude","session_id":""}`, time.Minute},
		"another provider": {`{"provider":"codex","session_id":"conv-1"}`, time.Minute},
		"a day old":        {`{"provider":"claude","session_id":"conv-1"}`, 25 * time.Hour},
		"no binding":       {"", 0},
	} {
		root, p := setup(t, c.binding, c.age)
		if r := startup.ObserveReadiness(context.Background(), p, root, policy, false); startup.MarshalChatAnswered(root, "claude", time.Now()) || !r.PlannerRunnable || r.SetupPending || r.Blocker != "" {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

// plannerProject is a set-up project whose planner is planner, with the
// named providers installed and none checked.
func plannerProject(t *testing.T, planner string, installed ...string) (string, *fakeProber) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, statepath.DirName, "marshal"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, statepath.DirName, "default-provider"), []byte(planner+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := healthyProject(root)
	delete(p.onPath, "claude")
	for _, name := range installed {
		p.onPath[name] = true
	}
	return root, p
}

// marshalStepsOn writes the Marshal's step log as a first MARSHAL tool call
// on provider leaves it.
func marshalStepsOn(t *testing.T, root, provider string) {
	t.Helper()
	now := time.Now().UTC()
	steps := `{"at":"` + now.Add(-time.Hour).Format(time.RFC3339) + `","kind":"start","text":"session on ` + provider + `","provider":"` + provider + `"}` + "\n" +
		`{"at":"` + now.Format(time.RFC3339) + `","kind":"read","text":"architecture context"}` + "\n"
	if err := os.WriteFile(filepath.Join(root, statepath.DirName, "marshal", "steps.jsonl"), []byte(steps), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkingMarshalEvidenceNeverHardensTheVerdict(t *testing.T) {
	for _, withClaude := range []bool{false, true} {
		installed := []string{"opencode"}
		if withClaude {
			installed = append(installed, "claude")
		}
		root, p := plannerProject(t, "opencode", installed...)
		observe := func() marshal.Readiness {
			return startup.ObserveReadiness(t.Context(), p, root, marshal.ReviewPolicy{}, false)
		}
		before := observe()
		if err := os.WriteFile(filepath.Join(root, statepath.DirName, "tmux-chat.json"), []byte(`{"provider":"opencode","session_id":"ses-1"}`), 0600); err != nil {
			t.Fatal(err)
		}
		r := observe()
		if !r.PlannerRunnable || r.SetupPending || before.Blocker != r.Blocker || before.SetupPending != r.SetupPending || r.FinalCheckEligible != withClaude {
			t.Fatalf("before %+v, after %+v", before, r)
		}
		if withClaude && r.Blocker != "" || !withClaude && !strings.Contains(r.Blocker, "opencode: Marshal MCP unavailable") {
			t.Fatalf("final checker: %+v", r)
		}
	}
}

// An unchecked qualified checker needs no setup.
func TestFinalCheckWaitingOnAnUncheckedProviderIsSetup(t *testing.T) {
	providers := map[string]marshal.ProviderReadiness{
		"opencode": {Installed: true, SignedIn: true},
		"claude":   {Installed: true, AuthUnknown: true},
	}
	r := marshal.ComputeReadiness("opencode", providers, marshal.ReviewPolicy{})
	if r.Blocker != "" || r.SetupPending || !r.FinalCheckEligible {
		t.Fatalf("%+v", r)
	}
	// Claude Code checked: a working OpenCode Marshal has nothing left to do.
	providers["claude"] = marshal.ProviderReadiness{Installed: true, SignedIn: true}
	if r := marshal.ComputeReadiness("opencode", providers, marshal.ReviewPolicy{}); r.Blocker != "" || !r.PlannerRunnable {
		t.Fatalf("OpenCode Marshal with Claude checked: %+v", r)
	}
	delete(providers, "claude")
	if r := marshal.ComputeReadiness("opencode", providers, marshal.ReviewPolicy{}); r.SetupPending || r.Blocker == "" {
		t.Fatalf("no provider could qualify, still a setup step: %+v", r)
	}
}

func TestPlannerSignOutAndUnavailabilityBlock(t *testing.T) {
	for reason, fact := range map[string]marshal.ProviderReadiness{
		"codex login":     {Installed: true},
		"quota exhausted": {Installed: true, AuthUnknown: true, Unavailable: "quota exhausted"},
	} {
		r := marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": fact, "claude": {Installed: true, AuthUnknown: true}}, marshal.ReviewPolicy{})
		if r.PlannerRunnable || r.SetupPending || !strings.Contains(r.Blocker, reason) {
			t.Fatalf("%s: %+v", reason, r)
		}
	}
}
