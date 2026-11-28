//go:build !governed

package app

import (
	"context"
	"errors"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func (r *Runtime) ingestArchitectureFindings(ctx context.Context, findings []aw.Finding) error {
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		_, err = r.store.ObserveArchitectureFindings(ctx, r.ProjectID(), findings)
		return err
	}
	if err != nil {
		return err
	}
	_, err = r.store.ObserveArchitectureWorkspace(ctx, r.ProjectID(), accepted.Contract, findings)
	return err
}
