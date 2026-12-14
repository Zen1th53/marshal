//go:build governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
)

// manualStructureArchitecture does not apply in the governed edition: it has
// no accepted-architecture store to register a structure draft in, so a
// Manual architecture order keeps the model-drafted review.
func (w *Workspace) manualStructureArchitecture(context.Context) (*app.ArchitectureReviewSession, string, bool, error) {
	return nil, "", false, nil
}
