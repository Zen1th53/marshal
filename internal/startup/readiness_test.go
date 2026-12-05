package startup_test

import (
	"context"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartupUsesSharedReadiness(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, statepath.DirName), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, statepath.DirName, "default-provider"), []byte("codex\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := healthyProject(root)
	p.onPath["codex"] = true
	r := startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{FinalModel: marshal.FinalModelOff}, false)
	if r.PlannerRunnable || !strings.Contains(r.Blocker, "codex login") {
		t.Fatalf("%+v", r)
	}
	env := healthyEnv(root)
	env.Readiness = &r
	a := startup.Assess(context.Background(), p, env)
	c, ok := a.Check("execution.readiness")
	if !ok || c.Summary != r.Blocker || a.Phase == startup.PhaseReady || a.ExecutionPermitted() {
		t.Fatalf("%+v", a)
	}
}

// TestPlannerWorkingAsMarshalIsNotUnchecked: a provider whose Marshal chat has
// answered (a conversation is bound in the chat binding) is working, so
// doctor and startup do not call it "not checked" and readiness is not
// degraded for it. A binding for another provider, without a conversation,
// or older than a day proves nothing.
func TestPlannerWorkingAsMarshalIsNotUnchecked(t *testing.T) {
	setup := func(t *testing.T, binding string, age time.Duration) (string, *fakeProber) {
		root := t.TempDir()
		dir := filepath.Join(root, statepath.DirName)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "default-provider"), []byte("claude\n"), 0600); err != nil {
			t.Fatal(err)
		}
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
		p := healthyProject(root)
		p.onPath["claude"] = true
		return root, p
	}
	policy := marshal.ReviewPolicy{FinalModel: marshal.FinalModelOff}
	root, p := setup(t, `{"provider":"claude","session_id":"conv-1"}`, time.Minute)
	if r := startup.ObserveReadiness(context.Background(), p, root, policy, false); !r.PlannerRunnable || r.SetupPending || strings.Contains(r.Blocker, "has not been checked") {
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
		if r := startup.ObserveReadiness(context.Background(), p, root, policy, false); r.PlannerRunnable || !strings.Contains(r.Blocker, "has not been checked") {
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

// TestWorkingMarshalEvidenceNeverHardensTheVerdict: with the default review
// policy, an OpenCode Marshal that answered while Claude Code is installed
// but not checked is no longer reported unchecked; the remaining step (a
// final checker) is a setup step, not a failure. With OpenCode alone, no
// provider could run the final check, and the evidence is not counted: the
// verdict stays the setup step it was, never a hard blocker that would stop
// the launch.
func TestWorkingMarshalEvidenceNeverHardensTheVerdict(t *testing.T) {
	binding := `{"provider":"opencode","session_id":"ses-1"}`
	write := func(t *testing.T, root string) {
		if err := os.WriteFile(filepath.Join(root, statepath.DirName, "tmux-chat.json"), []byte(binding), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, p := plannerProject(t, "opencode", "opencode", "claude")
	write(t, root)
	r := startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{}, false)
	if !r.PlannerRunnable || strings.Contains(r.Blocker, "opencode has not been checked") || r.Blocker != "" && !r.SetupPending {
		t.Fatalf("working OpenCode Marshal with Claude unchecked: %+v", r)
	}
	root, p = plannerProject(t, "opencode", "opencode")
	write(t, root)
	r = startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{}, false)
	if r.Blocker == "" || !r.SetupPending {
		t.Fatalf("evidence turned a setup step into a hard blocker: %+v", r)
	}
}

// TestFinalCheckWaitingOnAnUncheckedProviderIsSetup: a final check no
// checked provider can run, while an installed provider that would qualify
// is not checked yet, is a setup step (doctor DEGRADED), not a failure that
// stops the launch.
func TestFinalCheckWaitingOnAnUncheckedProviderIsSetup(t *testing.T) {
	providers := map[string]marshal.ProviderReadiness{
		"opencode": {Installed: true, SignedIn: true},
		"claude":   {Installed: true, AuthUnknown: true},
	}
	r := marshal.ComputeReadiness("opencode", providers, marshal.ReviewPolicy{})
	if !strings.HasPrefix(r.Blocker, "Final check needs a qualified provider") || !r.SetupPending {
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
