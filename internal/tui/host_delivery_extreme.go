//go:build !governed

package tui

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/permission"
)

func (w *Workspace) decideHostReadProposal(ctx context.Context, req permission.Request, allow bool, source string) (bool, error) {
	if w.executionHost == nil || !app.HostsProposalPermission(req) || req.SourceLaunch == "" || req.SourceOccurrence != req.ProposalID {
		return false, nil
	}
	if !w.executionHost.Brokers().OwnsBrokerLaunch(req.SourceLaunch) {
		return false, nil
	}
	control := w.controlSource()
	if control == nil {
		return true, errNoRuntime
	}
	a, _ := control.Authority.(*runtimeControlAuthority)
	if a == nil || a.localControl == nil {
		return true, errNoRuntime
	}
	return true, w.executionHost.DecideProposalPermission(a.localControl.Context(ctx), req, allow, source)
}

func (w *Workspace) sendNativeDecision(ctx context.Context, tr chattransport.Transport, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	if hosted, ok := tr.(*hostChatView); ok {
		return w.decideHostedAsk(ctx, hosted, ask, decision)
	}
	if w.executionClient == nil {
		return tr.Decide(ctx, ask, decision)
	}
	w.chat.mu.Lock()
	deliver := w.chat.hostDecide
	current := w.chat.tr == tr
	w.chat.mu.Unlock()
	if deliver == nil || !current {
		return errors.New("broker launch has no native decision receiver")
	}
	return deliver(ctx, ask, decision)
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
	if w.executionClient == nil {
		return tr.Send(ctx, turn)
	}
	w.chat.mu.Lock()
	send := w.chat.hostSend
	current := w.chat.tr == tr
	w.chat.mu.Unlock()
	if send == nil || !current {
		return errors.New("broker launch has no native receiver")
	}
	return send(ctx, turn)
}
