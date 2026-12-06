package app

import (
	"context"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

type conformanceOutcome struct {
	Policy    marshal.ConformancePolicy
	Findings  []string
	Omitted   bool
	Mandatory bool
	// RecordOnly is a Manual run: drift is recorded and flagged, never
	// returned. NoArchitecture is a project with no accepted architecture
	// yet, so there was nothing to check.
	RecordOnly     bool
	NoArchitecture bool
}

// EffectiveConformancePolicy returns the conformance policy in force for run
// and reports whether a mandatory architecture binding locks it to enforce.
func (s *MarshalService) EffectiveConformancePolicy(ctx context.Context, run marshal.Run) (marshal.ConformancePolicy, bool) {
	if s.hasMandatoryArchitectureObligation(ctx, run) {
		return marshal.ConformanceEnforce, true
	}
	return run.EffectiveReviewPolicy().Conformance, false
}

// architectureHandInForRun checks a hand-in against the accepted
// architecture under the run's mode and policy: Auto returns drift, Manual
// and warn only record it (see architectureHandInForRunEdition).
func (s *MarshalService) architectureHandInForRun(ctx context.Context, run marshal.Run, t marshal.Task, h marshal.HandIn) (conformanceOutcome, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return conformanceOutcome{Policy: run.EffectiveReviewPolicy().Conformance}, nil
	}
	return s.architectureHandInForRunEdition(ctx, run, t, h)
}

// architectureMergeGate checks a staged merge candidate against the
// accepted architecture over the whole run (its base to the candidate), so
// lanes that only together break the architecture are caught. refusal
// returns the task; err publishes nothing.
func (s *MarshalService) architectureMergeGate(ctx context.Context, run marshal.Run, t marshal.Task, in *marshal.MergeIntent) (refusal string, err error) {
	gate, refusal, err := s.architectureMergeGateEdition(ctx, run, t, in.Candidate)
	if err != nil || refusal != "" {
		return refusal, err
	}
	in.ArchitectureContract, in.ArchitectureReceipt = gate.ContractDigest, gate.Receipt
	return "", nil
}

// architectureDeliveryGate checks the head about to be delivered the same
// way, before any verification turn and before the target branch moves.
func (s *MarshalService) architectureDeliveryGate(ctx context.Context, run marshal.Run, head string) error {
	return s.architectureDeliveryGateEdition(ctx, run, head)
}

// reviewArchitecture is the architecture a review turn of run sees and
// whether a verdict on it is required. Manual mode stays as free as the
// provider's own CLI: its review turns carry no architecture obligation, so
// drift never returns a Manual task or reaches the chat as a return reason.
// The hand-in, merge and delivery checks still record Manual drift, and a
// mismatch a reviewer reports anyway is recorded as Manual drift too.
func (s *MarshalService) reviewArchitecture(ctx context.Context, run marshal.Run, t marshal.Task) (string, bool) {
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return "", false
	}
	return s.taskArchitecture(ctx, t)
}

// checkArchitectureReview refuses incomplete reviews and converts mismatches to returns.
func checkArchitectureReview(r *marshal.Review, required bool) error {
	if !required {
		return nil
	}
	if len(r.ArchitectureMismatches) > 0 {
		for _, mismatch := range r.ArchitectureMismatches {
			if !strings.Contains(mismatch, ":") {
				return errors.New("architecture review incomplete: mismatches require file:part")
			}
		}
		r.ArchitectureVerdict = "mismatches"
		r.Verdict = marshal.VerdictReturn
		r.Reasons = append(r.Reasons, r.ArchitectureMismatches...)
		return nil
	}
	if r.ArchitectureVerdict != "conforms" {
		return errors.New("architecture review incomplete: state conforms or list ArchitectureMismatches with file:part")
	}
	return nil
}
