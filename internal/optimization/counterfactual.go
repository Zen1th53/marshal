package optimization

import (
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/learning"
)

// EvalMethod is how a counterfactual obtained its alternate outcome.
type EvalMethod string

const (
	// MethodReplay re-executes the recorded task against a sandboxed copy of
	// the exact tree, with network disabled and no production credentials.
	MethodReplay EvalMethod = "REPLAY"
)

// Route is one governed path a task could take.
type Route struct {
	TaskClass       string `json:"task_class"`
	Provider        string `json:"provider"`
	ProviderVersion string `json:"provider_version"`
	Model           string `json:"model"`
	Harness         string `json:"harness"`
	HarnessVersion  string `json:"harness_version"`
	// NativeEffort is the harness-native reasoning or effort setting.
	NativeEffort string `json:"native_effort,omitempty"`
	// VerifierPolicy names the verification strategy the route uses.
	VerifierPolicy string `json:"verifier_policy"`
}

// SideEffect is an external action a task performed. Counterfactual evaluation
// reads these to decide whether re-running is safe.
type SideEffect struct {
	Kind string `json:"kind"`
	// Destructive marks an effect that cannot be undone or that would cause
	// harm if repeated: a push, a deploy, a delete, a payment, a message sent.
	Destructive bool   `json:"destructive"`
	Target      string `json:"target,omitempty"`
}

// FactualRun is what actually happened: the route taken and the outcome it
// produced, as recorded by Process 05 and verified by Process 06.
type FactualRun struct {
	TaskID  string           `json:"task_id"`
	Route   Route            `json:"route"`
	Outcome learning.Outcome `json:"outcome"`
	// VerifierResult is the Process 06 verdict, not the agent's self-report.
	VerifierResult Status   `json:"verifier_result"`
	Metrics        []Metric `json:"metrics,omitempty"`
	// SideEffects are the external actions the factual run performed.
	SideEffects []SideEffect `json:"side_effects,omitempty"`
	// ReplayClass carries the Process 07 judgement about reproducibility.
	ReplayClass learning.ReplayClass `json:"replay_class"`
	// TreeDigest and EnvironmentDigest bind the run to an exact state.
	TreeDigest        string `json:"tree_digest"`
	EnvironmentDigest string `json:"environment_digest"`
	ObservedAt        time.Time
}

// SandboxPolicy bounds a replay. The defaults are the safe ones: a zero value
// permits nothing.
type SandboxPolicy struct {
	// NetworkEnabled must be explicitly set. Replay runs with network disabled
	// by default, because a replayed task that can reach the internet can
	// still change the world.
	NetworkEnabled bool `json:"network_enabled"`
	// ProductionCredentials must never be true. The field exists so a request
	// for them is refused explicitly rather than silently ignored.
	ProductionCredentials bool `json:"production_credentials"`
	// WritableRoot is the only path the replay may write to.
	WritableRoot string `json:"writable_root"`
	// MaxWallMillis and MaxMemoryBytes bound the resources a replay may use.
	MaxWallMillis  int64 `json:"max_wall_millis"`
	MaxMemoryBytes int64 `json:"max_memory_bytes"`
	// Seeds make a replay deterministic where the task permits it.
	Seeds []string `json:"seeds,omitempty"`
}

// Counterfactual is one evaluated alternate-route comparison.
type Counterfactual struct {
	ID      string     `json:"counterfactual_id"`
	Method  EvalMethod `json:"method"`
	Factual FactualRun `json:"factual"`
	// Alternate is the governed route being asked about.
	Alternate Route `json:"alternate_route"`
	// AlternateOutcome and AlternateVerifier are what the alternate route
	// actually produced under evaluation. They are never predicted.
	AlternateOutcome  learning.Outcome `json:"alternate_outcome"`
	AlternateVerifier Status           `json:"alternate_verifier_result"`
	AlternateMetrics  []Metric         `json:"alternate_metrics,omitempty"`
	// Sandbox records the bounds the evaluation ran under.
	Sandbox SandboxPolicy `json:"sandbox"`
	// Limitations states what this comparison does not establish. A
	// counterfactual is always partial evidence, and saying so is part of the
	// record rather than a caveat left to the reader.
	Limitations []string `json:"limitations,omitempty"`
	// ClusterID groups counterfactuals sharing an evidence source.
	ClusterID   string `json:"cluster_id"`
	Provenance  string `json:"provenance"`
	EvaluatedAt time.Time
	Digest      string `json:"digest"`
}

// Verdict is what a counterfactual comparison concluded.
type Verdict string

const (
	// VerdictAlternateBetter means the alternate route reached a verified
	// outcome the factual route did not.
	VerdictAlternateBetter Verdict = "ALTERNATE_BETTER"
	// VerdictFactualBetter means the factual route did better.
	VerdictFactualBetter Verdict = "FACTUAL_BETTER"
	// VerdictEquivalent means neither route was better on verified outcome.
	VerdictEquivalent Verdict = "EQUIVALENT"
	// VerdictUnknown means the comparison could not be made. It is not a tie.
	VerdictUnknown Verdict = "UNKNOWN"
)

// Compare reports what the counterfactual established.
//
// Verified outcome dominates. A route that was cheaper and faster but did not
// reach a verified outcome did not do better, because Process 08 optimizes
// outcomes rather than the numbers that are easiest to move. Cost and latency
// only separate routes that reached the same verified outcome, and only when
// both were actually measured.
func Compare(c Counterfactual) Verdict {
	if c.Factual.VerifierResult == StatusUnknown || c.AlternateVerifier == StatusUnknown {
		return VerdictUnknown
	}
	if c.Factual.VerifierResult == StatusNotRun || c.AlternateVerifier == StatusNotRun {
		return VerdictUnknown
	}

	factualVerified := c.Factual.Outcome == learning.OutcomeVerifiedComplete &&
		c.Factual.VerifierResult == StatusPass
	alternateVerified := c.AlternateOutcome == learning.OutcomeVerifiedComplete &&
		c.AlternateVerifier == StatusPass

	switch {
	case alternateVerified && !factualVerified:
		return VerdictAlternateBetter
	case factualVerified && !alternateVerified:
		return VerdictFactualBetter
	case !factualVerified && !alternateVerified:
		return VerdictEquivalent
	}

	// Both reached a verified outcome. Only measured metrics may separate them.
	factualCost, okF := metricValue(c.Factual.Metrics, "cost_micros")
	alternateCost, okA := metricValue(c.AlternateMetrics, "cost_micros")
	if okF && okA {
		if alternateCost < factualCost {
			return VerdictAlternateBetter
		}
		if factualCost < alternateCost {
			return VerdictFactualBetter
		}
	}
	return VerdictEquivalent
}

func metricValue(metrics []Metric, name string) (float64, bool) {
	for _, m := range metrics {
		if m.Name == name && m.Measured() {
			return *m.Value, true
		}
	}
	return 0, false
}

// Verify reports whether a stored counterfactual still matches its digest.
func (c Counterfactual) Verify() error {
	want := c.Digest
	if want == "" {
		return fmt.Errorf("%w: missing digest", ErrInvalid)
	}
	c.Digest = ""
	got, err := digest(c)
	if err != nil {
		return err
	}
	if got != want {
		return ErrTampered
	}
	return nil
}
