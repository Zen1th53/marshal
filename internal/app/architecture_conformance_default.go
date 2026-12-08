//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The governed edition has no project contract to check against.
func (s *MarshalService) hasMandatoryArchitectureObligation(context.Context, marshal.Run) bool {
	return false
}

func (s *MarshalService) architectureHandInForRunEdition(_ context.Context, run marshal.Run, _ marshal.Task, _ marshal.HandIn) (conformanceOutcome, error) {
	return conformanceOutcome{Policy: run.EffectiveReviewPolicy().Conformance}, nil
}

// ArchitectureCheck has nothing to check in the governed edition.
func (r *Runtime) ArchitectureCheck(context.Context, string) (archconform.Report, error) {
	return archconform.Report{Status: archconform.Unchecked, Reason: "the governed edition has no accepted-architecture store"}, nil
}

// architectureGate is empty in the governed edition: it checks no change.
type architectureGate struct {
	Contract projectcontext.ContractRef
	Receipt  string
}

func (s *MarshalService) architectureMergeGateEdition(context.Context, marshal.Run, marshal.Task, string) (architectureGate, string, error) {
	return architectureGate{}, "", nil
}

func (s *MarshalService) architectureDeliveryGateEdition(ctx context.Context, _ marshal.Run, _ string) (context.Context, error) {
	return ctx, nil
}

func (s *MarshalService) architectureIntentCurrentEdition(context.Context, marshal.Run, *marshal.MergeIntent) string {
	return ""
}

func (s *MarshalService) architectureReceiptCurrentEdition(context.Context, marshal.Run, *marshal.MergeIntent) string {
	return ""
}
