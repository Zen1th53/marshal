//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The governed edition has no project contract to check against.
func (s *MarshalService) architectureHandInEdition(context.Context, marshal.Task, marshal.HandIn) error {
	return nil
}

func (s *MarshalService) hasMandatoryArchitectureObligation(context.Context, marshal.Run) bool {
	return false
}

func (s *MarshalService) architectureHandInForRunEdition(_ context.Context, run marshal.Run, _ marshal.Task, _ marshal.HandIn) (conformanceOutcome, error) {
	return conformanceOutcome{Policy: run.EffectiveReviewPolicy().Conformance}, nil
}

// architectureGate is empty in the governed edition: it checks no change.
type architectureGate struct {
	ContractDigest, Receipt string
}

func (s *MarshalService) architectureMergeGateEdition(context.Context, marshal.Run, marshal.Task, string) (architectureGate, string, error) {
	return architectureGate{}, "", nil
}

func (s *MarshalService) architectureDeliveryGateEdition(context.Context, marshal.Run, string) error {
	return nil
}

func (s *MarshalService) architectureIntentCurrentEdition(context.Context, *marshal.MergeIntent) string {
	return ""
}
