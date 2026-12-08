//go:build governed

package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
)

// ProjectGeneratedRevision has no accepted architecture to revise: the
// governed edition keeps none.
func (r *Runtime) ProjectGeneratedRevision(context.Context, string, []archconform.Pair) (GeneratedRevision, error) {
	return GeneratedRevision{}, fmt.Errorf("%w: the governed edition has no accepted-architecture store", model.ErrPolicyDenied)
}

func (*Runtime) ArchitectureRevisionCommit(context.Context) string { return "" }

// RegisterProjectGeneratedRevision has no store to register a revision in.
func (r *Runtime) RegisterProjectGeneratedRevision(context.Context, []archconform.Pair) (GeneratedRevision, error) {
	return GeneratedRevision{}, fmt.Errorf("%w: the governed edition has no accepted-architecture store", model.ErrPolicyDenied)
}
