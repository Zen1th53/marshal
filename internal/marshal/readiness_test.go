package marshal

import (
	"strings"
	"testing"
	"time"
)

func TestReadinessPlannerLeads(t *testing.T) {
	providers := map[string]ProviderReadiness{"codex": {Installed: true}, "claude": {Installed: true, SignedIn: true}}
	r := ComputeReadiness("codex", providers, ReviewPolicy{})
	if r.PlannerRunnable || !strings.Contains(r.Blocker, "codex login") || !r.FinalCheckEligible || len(r.Workers) != 1 {
		t.Fatalf("%+v", r)
	}
	providers["codex"] = ProviderReadiness{Installed: true, SignedIn: true}
	if r := ComputeReadiness("codex", providers, ReviewPolicy{}); r.Blocker != "" || !r.PlannerRunnable {
		t.Fatalf("%+v", r)
	}
}

func TestReadinessFinalGuarantees(t *testing.T) {
	p := map[string]ProviderReadiness{"codex": {Installed: true, SignedIn: true}}
	for _, tc := range []struct {
		name              string
		policy            ReviewPolicy
		eligible, confirm bool
		text              string
	}{
		{"codex only", ReviewPolicy{}, true, false, "native model identity"},
		{"pinned unavailable", ReviewPolicy{FinalProvider: "claude"}, false, true, "closure will wait"},
		{"legacy final off", ReviewPolicy{FinalModel: FinalModelOff}, true, false, "native model identity"},
		{"review off", ReviewPolicy{CrossReview: CrossReviewOff}, true, true, "Review is Off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ComputeReadiness("codex", p, tc.policy)
			if r.FinalCheckEligible != tc.eligible || r.NeedsConfirmation != tc.confirm || !strings.Contains(r.Guarantee, tc.text) {
				t.Fatalf("%+v", r)
			}
			if tc.policy.FinalModel == FinalModelOff && r.Blocker != "" {
				t.Fatal(r.Blocker)
			}
		})
	}
}

func TestReadinessMissingAndLimitedPlanner(t *testing.T) {
	if r := ComputeReadiness("codex", map[string]ProviderReadiness{"codex": {Installed: true, AuthUnknown: true}}, ReviewPolicy{}); !r.PlannerRunnable {
		t.Fatal("unknown sign-in should be checked on first use")
	}
	for _, p := range []ProviderReadiness{{}, {Installed: true, SignedIn: false}, {Installed: true, SignedIn: true, Unavailable: "quota exhausted"}} {
		r := ComputeReadiness("codex", map[string]ProviderReadiness{"codex": p}, ReviewPolicy{})
		if r.PlannerRunnable || r.Blocker == "" {
			t.Fatalf("%+v", r)
		}
	}
}

func TestFinalProviderPolicySnapshot(t *testing.T) {
	policy := DefaultReviewPolicy()
	policy.FinalProvider = "codex"
	snapshot := NewReviewPolicySnapshot(policy, "digest", "owner", time.Now())
	policy.FinalProvider = "claude"
	if snapshot.Policy().FinalProvider != "codex" || snapshot.Validate() != nil {
		t.Fatal("final provider pin not preserved")
	}
	snapshot.FinalProvider = ""
	if snapshot.Policy().FinalProvider != "any" {
		t.Fatal("legacy snapshot did not default to any provider")
	}
	snapshot.FinalProvider = "unknown"
	if snapshot.Validate() == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestReadinessFinalCheckerCapabilities(t *testing.T) {
	for _, tc := range []struct {
		provider string
		disabled bool
		want     string
	}{
		{"opencode", false, "Marshal MCP unavailable"},
		{"codex", true, "enable the provider"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			p := ProviderReadiness{Installed: true, SignedIn: true, Disabled: tc.disabled}
			if !p.Runnable() {
				t.Fatal("fixture must be runnable")
			}
			r := ComputeReadiness(tc.provider, map[string]ProviderReadiness{tc.provider: p}, ReviewPolicy{})
			if tc.provider == "opencode" {
				if r.Blocker != OpenCodeOnlyBlocker || r.PlannerRunnable || r.FinalCheckEligible || !strings.Contains(strings.Join(FinalCheckerGaps(tc.provider, true, false, "", r.ReviewPolicy), " "), tc.want) {
					t.Fatalf("%+v", r)
				}
			} else if r.FinalCheckEligible || !strings.Contains(r.Blocker, tc.want) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestReadinessWithNoProviderInstalledSaysInstallFirst(t *testing.T) {
	none := map[string]ProviderReadiness{"claude": {}, "codex": {}, "agy": {}, "opencode": {}}
	for _, planner := range []string{"", "codex"} {
		r := ComputeReadiness(planner, none, ReviewPolicy{})
		if r.Blocker != NoProviderBlocker || !r.SetupPending || r.PlannerRunnable {
			t.Fatalf("planner %q: %#v", planner, r)
		}
		if strings.Contains(r.Blocker, "/provider use") || strings.Contains(r.Blocker, planner+" can't") && planner != "" {
			t.Fatalf("blocker names a planner nobody chose: %q", r.Blocker)
		}
	}
	// One installed CLI: Marshal chooses by itself.
	some := map[string]ProviderReadiness{"claude": {Installed: true, SignedIn: true}}
	if r := ComputeReadiness("", some, ReviewPolicy{}); r.Blocker != NoPlannerBlocker || r.SignInNeeded {
		t.Fatalf("blocker = %q", r.Blocker)
	}
}

// Only a known sign-out asks for a sign-in; an unknown one stays unknown.
func TestReadinessNamesTheSignInOnlyWhenKnown(t *testing.T) {
	providers := map[string]ProviderReadiness{"codex": {Installed: true}, "opencode": {Installed: true, SignedIn: true}}
	if r := ComputeReadiness("", providers, ReviewPolicy{}); !r.SignInNeeded || !r.SetupPending || r.Blocker != "codex is not signed in: run `codex login` in a terminal." {
		t.Fatalf("signed out: %+v", r)
	}
	providers["claude"] = ProviderReadiness{Installed: true, AuthUnknown: true}
	if r := ComputeReadiness("", providers, ReviewPolicy{}); r.SignInNeeded || r.Blocker != NoPlannerBlocker {
		t.Fatalf("unknown: %+v", r)
	}
}
