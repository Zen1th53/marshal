package optimization

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/learning"
)

func cfNow() time.Time { return time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC) }

func cfRoute(provider string) Route {
	return Route{
		TaskClass: "go-refactor", Provider: provider, ProviderVersion: "1.0",
		Model: "m", Harness: "h", HarnessVersion: "0.9", VerifierPolicy: "standard",
	}
}

func cfSandbox() SandboxPolicy {
	return SandboxPolicy{
		WritableRoot: "/tmp/replay", MaxWallMillis: 60_000, MaxMemoryBytes: 1 << 30,
	}
}

func cfFactual(outcome learning.Outcome, verifier Status) FactualRun {
	return FactualRun{
		TaskID: "task-1", Route: cfRoute("codex"), Outcome: outcome,
		VerifierResult: verifier, ReplayClass: learning.ReplayExact,
		TreeDigest: "tree", EnvironmentDigest: "env", ObservedAt: cfNow(),
	}
}

func metric(name string, v float64) Metric {
	return Metric{Name: name, Value: &v, Unit: "micros", Source: "provider", Method: "reported"}
}

// A counterfactual altered after the fact is detectable.
func TestCounterfactualTamperIsDetected(t *testing.T) {
	c := Counterfactual{
		ID: "cf-1", Method: MethodReplay, Provenance: "test", ClusterID: "c1",
		Factual:          cfFactual(learning.OutcomeFailed, StatusFail),
		Alternate:        cfRoute("claude"),
		AlternateOutcome: learning.OutcomeVerifiedComplete, AlternateVerifier: StatusPass,
		Sandbox: cfSandbox(),
	}
	d, err := digest(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Digest = d
	if err := c.Verify(); err != nil {
		t.Fatalf("original counterfactual did not verify: %v", err)
	}
	c.AlternateOutcome = learning.OutcomeFailed
	if err := c.Verify(); !errors.Is(err, ErrTampered) {
		t.Fatalf("Verify err = %v, want ErrTampered", err)
	}
}

// Verified outcome dominates. A cheaper, faster route that did not verify did
// not do better.
func TestCompareRanksVerifiedOutcomeAboveCost(t *testing.T) {
	c := Counterfactual{
		Factual: FactualRun{
			Outcome: learning.OutcomeVerifiedComplete, VerifierResult: StatusPass,
			Metrics: []Metric{metric("cost_micros", 5000)},
		},
		AlternateOutcome: learning.OutcomeFailed, AlternateVerifier: StatusFail,
		AlternateMetrics: []Metric{metric("cost_micros", 10)},
	}
	if got := Compare(c); got != VerdictFactualBetter {
		t.Fatalf("verdict = %s, want FACTUAL_BETTER despite the cheaper alternate", got)
	}
}

// Cost only separates routes that both reached a verified outcome.
func TestCompareUsesCostOnlyAmongVerifiedRoutes(t *testing.T) {
	c := Counterfactual{
		Factual: FactualRun{
			Outcome: learning.OutcomeVerifiedComplete, VerifierResult: StatusPass,
			Metrics: []Metric{metric("cost_micros", 5000)},
		},
		AlternateOutcome: learning.OutcomeVerifiedComplete, AlternateVerifier: StatusPass,
		AlternateMetrics: []Metric{metric("cost_micros", 1000)},
	}
	if got := Compare(c); got != VerdictAlternateBetter {
		t.Fatalf("verdict = %s, want ALTERNATE_BETTER on measured cost", got)
	}
}

// An unmeasured cost cannot separate two routes: it is not a cost of zero.
func TestCompareIgnoresUnmeasuredCost(t *testing.T) {
	c := Counterfactual{
		Factual: FactualRun{
			Outcome: learning.OutcomeVerifiedComplete, VerifierResult: StatusPass,
			Metrics: []Metric{{Name: "cost_micros", Source: "provider"}},
		},
		AlternateOutcome: learning.OutcomeVerifiedComplete, AlternateVerifier: StatusPass,
		AlternateMetrics: []Metric{{Name: "cost_micros", Source: "provider"}},
	}
	if got := Compare(c); got != VerdictEquivalent {
		t.Fatalf("verdict = %s, want EQUIVALENT when neither cost was measured", got)
	}
}

// UNKNOWN is not a tie. A comparison that could not be made says so.
func TestCompareKeepsUnknownDistinctFromEquivalent(t *testing.T) {
	for _, status := range []Status{StatusUnknown, StatusNotRun} {
		c := Counterfactual{
			Factual:           FactualRun{Outcome: learning.OutcomeVerifiedComplete, VerifierResult: status},
			AlternateOutcome:  learning.OutcomeVerifiedComplete,
			AlternateVerifier: StatusPass,
		}
		if got := Compare(c); got != VerdictUnknown {
			t.Errorf("factual verifier %s: verdict = %s, want UNKNOWN", status, got)
		}
	}
}
