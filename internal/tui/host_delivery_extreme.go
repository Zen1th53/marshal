//go:build !governed

package tui

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// sendNativeTurn uses the host's retained receiver once launch composition
// has selected host ownership. The broker serializes admission with revocation.
func (w *Workspace) sendNativeTurn(ctx context.Context, tr chattransport.Transport, turn chattransport.Turn) error {
	if w.executionHost == nil {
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
