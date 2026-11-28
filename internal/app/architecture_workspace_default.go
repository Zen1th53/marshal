//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
)

func (r *Runtime) ArchitectureWorkspace(ctx context.Context, _ ...architectureworkspace.Finding) (architectureworkspace.Snapshot, error) {
	v := architectureworkspace.Snapshot{Notice: "Accepted project contracts are unavailable in this edition."}
	if r != nil && r.store != nil {
		var err error
		v.History, err = r.store.ArchitectureSetHistory(ctx, r.ProjectID())
		return v, err
	}
	return v, nil
}
