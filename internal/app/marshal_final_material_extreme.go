//go:build !governed

package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

type finalPreviewKey struct{}

var errFinalPreview = errors.New("final review manifest collected")

// Preview on a disposable target. The resolver stops before admission. Every
// real invocation still re-reads and fences the current authoritative inputs.
func (m *MarshalCLI) finalRenderer(ctx context.Context) (finalRender, error) {
	if m.designReview || m.manualPlanning || standaloneManualTurn(ctx) {
		// Standalone turns have no required packet. Their finish callback
		// validates the actual executable and cannot run during preview.
		return func(s string) (string, error) { return s, nil }, nil
	}
	preview := *m
	if t := m.requiredArchitectureTarget; t != nil {
		copyTarget := *t
		copyTarget.cli = &preview
		preview.requiredArchitectureTarget = &copyTarget
	}
	var manifest projectcontext.Manifest
	_, _, finish, err := preview.prepareRequiredMarshalModelTurn(context.WithValue(ctx, finalPreviewKey{}, &manifest), "")
	if errors.Is(err, errFinalPreview) {
		return func(s string) (string, error) {
			packet, err := projectcontext.RenderWithPrefix(manifest, s, requiredProviderEnvelopeBytes)
			return packet.Text, err
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return func(s string) (string, error) { return s, nil }, finish()
}
