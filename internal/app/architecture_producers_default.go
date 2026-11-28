//go:build governed

package app

import (
	"context"
	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
)

func (r *Runtime) ingestArchitectureFindings(ctx context.Context, findings []aw.Finding) error {
	_, err := r.store.ObserveArchitectureFindings(ctx, r.ProjectID(), findings)
	return err
}
