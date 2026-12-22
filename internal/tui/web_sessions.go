package tui

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// A page may still show the last conversation after a change of binding.
// Only resume from the one the owner is looking at.
func (w *Workspace) webSessions() webboard.ConversationControl {
	c := w.webConversationControl()
	c.Resume = func(ctx context.Context, shown, target, request string) (control.SessionReply, error) {
		if loadChatBinding(w.providerRoot()).Conversation != shown {
			return control.SessionReply{}, fmt.Errorf("%w: the open conversation changed, refresh the list", model.ErrConflict)
		}
		return w.conversationOperation(ctx, target, request, control.ResumeSession{})
	}
	return c
}
