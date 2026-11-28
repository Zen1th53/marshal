//go:build governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/permission"
)

func (w *Workspace) decideHostReadProposal(context.Context, permission.Request, bool, string) (bool, error) {
	return false, nil
}

func (w *Workspace) sendNativeTurn(ctx context.Context, tr chattransport.Transport, turn chattransport.Turn) error {
	return tr.Send(ctx, turn)
}

func (w *Workspace) sendNativeDecision(ctx context.Context, tr chattransport.Transport, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	return tr.Decide(ctx, ask, decision)
}
