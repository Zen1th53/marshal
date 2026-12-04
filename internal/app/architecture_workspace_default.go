//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func (r *Runtime) ArchitectureWorkspace(ctx context.Context, _ ...architectureworkspace.Finding) (architectureworkspace.Snapshot, error) {
	v := architectureworkspace.Snapshot{Notice: "Accepted project contracts are unavailable in this edition."}
	if r != nil && r.store != nil {
		var err error
		records, readErr := r.store.ReadArchitectureWorkspace(ctx, r.ProjectID())
		if readErr != nil {
			return v, readErr
		}
		v = records.Overlay(v)
		v.History, err = r.store.ArchitectureSetHistory(ctx, r.ProjectID())
		return v, err
	}
	return v, nil
}

func (*Runtime) architectureReviewConformance(context.Context, projectcontext.Contract) ([]architectureworkspace.Finding, string) {
	return nil, ""
}
