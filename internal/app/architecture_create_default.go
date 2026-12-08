//go:build governed

package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// ProjectStructureDraft drafts the architecture of the project from its
// working tree with no model. The governed edition has no architecture
// store: the draft is only shown.
func (r *Runtime) ProjectStructureDraft(ctx context.Context, _ string) (StructureDraft, error) {
	base := structureBase(projectcontext.ProjectBinding{CanonicalID: r.ProjectID(), StorageID: r.ProjectID()})
	base.ReviewedInventoryDigest = strings.Repeat("0", 64)
	out, _, err := structureDraftOf(ctx, r.ProjectRoot(), "", base)
	return out, err
}

// RegisterProjectStructureDraft has no store to register a draft in.
func (r *Runtime) RegisterProjectStructureDraft(context.Context) (StructureDraft, error) {
	return StructureDraft{}, fmt.Errorf("%w: the governed edition has no accepted-architecture store", model.ErrPolicyDenied)
}
