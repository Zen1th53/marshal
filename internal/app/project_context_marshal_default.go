//go:build governed

package app

import (
	"context"
	"encoding/json"
	"time"
)

type requiredMarshalTurnPreparation struct{}
type requiredMarshalTurnCapture struct{}

func (*MarshalCLI) resetRequiredMarshalTurn()                 {}
func (*MarshalCLI) prepareRequiredMarshalBinary(string) error { return nil }
func (*MarshalCLI) validateRequiredMarshalBinary() error      { return nil }
func (*MarshalCLI) decodeRequiredMarshalResult(payload []byte, out any) error {
	return json.Unmarshal(payload, out)
}
func (*MarshalCLI) captureRequiredMarshalTurn(string, string, []byte, []byte, string, string, time.Time, time.Time, string) {
}

func (*MarshalCLI) prepareRequiredMarshalModelTurn(ctx context.Context, prompt string) (context.Context, string, func() error, error) {
	return ctx, prompt, func() error { return nil }, nil
}

// requiredVerifierAttributionGap: Community records the independent verifier's
// own evidence and needs no native model identity from it.
func requiredVerifierAttributionGap(string) string { return "" }

// providerLimitFallback: Community keeps its role provider choice unchanged.
const providerLimitFallback = false
