//go:build governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
)

// The governed edition keeps its own gates: a chat order is not saved for
// later while a step runs, so there is nothing to apply after one.
func (w *Workspace) kickDeferredOwnerOrders(string) {}

func (w *Workspace) resumeDeferredOwnerOrders() {}

func (w *Workspace) saveTypedOwnerEdit(context.Context, string, app.ManualTaskEdit, string) (string, bool) {
	return "", false
}

func (w *Workspace) saveTypedOwnerBuild(context.Context, string, string, string) (string, bool) {
	return "", false
}
