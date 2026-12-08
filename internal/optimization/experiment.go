package optimization

import (
	"fmt"
	"strings"
	"time"
)

// ExperimentResult is one measured outcome for one task under one
// configuration.
//
// Every attempt is recorded, including the failures and the runs that broke.
// Dropping a failed attempt and reporting the rest is how a candidate is made
// to look better than it is, so quarantine and UNKNOWN are states here rather
// than reasons to omit a row.
type ExperimentResult struct {
	ID        string `json:"result_id"`
	TaskID    string `json:"task_id"`
	TaskClass string `json:"task_class"`
	// Attempt distinguishes repeated runs of the same task. Retries are kept,
	// not collapsed into their best outcome.
	Attempt int `json:"attempt"`
	// Outcome is the verified result, not the agent's self-report.
	Outcome Status `json:"outcome"`
	// Regression marks a result worse than the baseline on this task.
	Regression bool `json:"regression"`
	// Quarantined marks a result excluded from analysis because the run was
	// contaminated. QuarantineReason says why; a quarantine without a reason
	// is not accepted.
	Quarantined      bool     `json:"quarantined"`
	QuarantineReason string   `json:"quarantine_reason,omitempty"`
	Metrics          []Metric `json:"metrics,omitempty"`
	// ClusterID groups results sharing an evidence source.
	ClusterID string `json:"cluster_id"`
	// Holdout marks a result from the held-out split.
	Holdout    bool `json:"holdout"`
	ObservedAt time.Time
	// Digest binds every individual attempt to its observed outcome and
	// provenance. Promotion evidence is only as trustworthy as its smallest
	// record; a protected cycle containing mutable experiment rows is not
	// actually tamper-evident.
	Digest string `json:"digest"`
}

// NewExperimentResult validates and seals one observed attempt. It never
// fills in UNKNOWN or NOT_RUN with a more convenient outcome.
func NewExperimentResult(r ExperimentResult, now time.Time) (ExperimentResult, error) {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.TaskID) == "" {
		return ExperimentResult{}, fmt.Errorf("%w: experiment result identity", ErrInvalid)
	}
	if !ValidStatus(r.Outcome) {
		return ExperimentResult{}, fmt.Errorf("%w: experiment result outcome", ErrInvalid)
	}
	if r.Quarantined && strings.TrimSpace(r.QuarantineReason) == "" {
		return ExperimentResult{}, fmt.Errorf("%w: quarantined result has no reason", ErrInvalid)
	}
	if r.ObservedAt.IsZero() {
		r.ObservedAt = now
	}
	r.Digest = ""
	d, err := digest(r)
	if err != nil {
		return ExperimentResult{}, err
	}
	r.Digest = d
	return r, nil
}

// Verify reports whether an experiment result still matches its digest.
func (r ExperimentResult) Verify() error {
	want := r.Digest
	if want == "" {
		return fmt.Errorf("%w: experiment result missing digest", ErrInvalid)
	}
	r.Digest = ""
	got, err := digest(r)
	if err != nil {
		return err
	}
	if got != want {
		return ErrTampered
	}
	return nil
}

// BenchmarkKind names a supported external evaluation.
type BenchmarkKind string

const (
	BenchmarkTerminal BenchmarkKind = "TERMINAL_BENCH"
)

// AblationMode is one of the six required orchestration configurations.
type AblationMode string

// BenchmarkManifest is the machine-readable provenance for one evaluation run.
//
// Without this, a score is a number with no way to reproduce it, and the pack
// is explicit that insufficient provenance cannot authorize promotion.
type BenchmarkManifest struct {
	ID   string        `json:"manifest_id"`
	Kind BenchmarkKind `json:"benchmark"`
	// Version pins the benchmark itself.
	Version string `json:"benchmark_version"`
	// EvaluatorVersion pins the harness that judged the results. For
	// SWE-bench Verified only the official evaluator's verdict counts.
	EvaluatorVersion string `json:"evaluator_version"`
	// Official marks a run performed with the benchmark's own harness. An
	// unofficial run is never reported as an official score.
	Official bool `json:"official"`
	// DatasetSnapshot identifies the exact task set.
	DatasetSnapshot  string            `json:"dataset_snapshot"`
	TaskIDs          []string          `json:"task_ids"`
	MarshalSHA       string            `json:"marshal_sha"`
	ConfigDigest     string            `json:"config_digest"`
	ModelVersions    map[string]string `json:"model_versions"`
	HarnessVersions  map[string]string `json:"harness_versions"`
	ToolVersions     map[string]string `json:"tool_versions,omitempty"`
	EnvironmentImage string            `json:"environment_image"`
	Seeds            []string          `json:"seeds,omitempty"`
	BudgetMicros     *int64            `json:"budget_micros,omitempty"`
	Mode             AblationMode      `json:"mode,omitempty"`
	StartedAt        time.Time
	FinishedAt       time.Time
	// Exclusions records tasks left out and why. An undisclosed exclusion is
	// how a hard subset quietly disappears from a score.
	Exclusions []Exclusion `json:"exclusions,omitempty"`
	Digest     string      `json:"digest"`
}

// Exclusion records one task omitted from a run, with its reason.
type Exclusion struct {
	TaskID string `json:"task_id"`
	Reason string `json:"reason"`
}

// Verify reports whether a stored manifest still matches its digest.
func (m BenchmarkManifest) Verify() error {
	want := m.Digest
	if want == "" {
		return fmt.Errorf("%w: missing digest", ErrInvalid)
	}
	m.Digest = ""
	got, err := digest(m)
	if err != nil {
		return err
	}
	if got != want {
		return ErrTampered
	}
	return nil
}
