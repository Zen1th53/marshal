//go:build governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
)

// registerGeneratedRevision has no accepted architecture to revise in the
// governed edition: the runtime refuses it.
func (w *Workspace) registerGeneratedRevision(ctx context.Context, _ bool) (app.GeneratedRevision, error) {
	if w.runtime == nil {
		return app.GeneratedRevision{}, errNoRuntime
	}
	return w.runtime.RegisterProjectGeneratedRevision(ctx, nil)
}
