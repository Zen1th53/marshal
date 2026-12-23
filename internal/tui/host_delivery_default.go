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

func (w *Workspace) sendNativeDecision(ctx context.Context, tr chattransport.Transport, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	if hosted, ok := tr.(*hostChatView); ok {
		return w.decideHostedAsk(ctx, hosted, ask, decision)
	}
	return tr.Decide(ctx, ask, decision)
}

// sendNativeTurn gives a message to the Marshal's conversation in the host.
func (w *Workspace) sendNativeTurn(ctx context.Context, tr chattransport.Transport, turn chattransport.Turn) (err error) {
	switch view := tr.(type) {
	case *hostChatView:
		// Whose message starts the turn is noted when the host hands it over.
		return w.sendHostedTurn(ctx, view, turn)
	case *clientChat:
		return w.sendFromClient(ctx, view, turn)
	}
	// Whose message starts the turn is noted before it can start.
	key := turn.ID
	if key == "" {
		key = chattransport.NewTurn("").ID
	}
	revert := w.noteNativeTurn(key, turn.Owner, turn.Text)
	defer func() {
		if err != nil {
			revert()
		}
	}()
	return tr.Send(ctx, turn)
}
