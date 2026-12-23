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
	from := func(ctx context.Context, shown, target, request string, op control.SessionOperation) (control.SessionReply, error) {
		if loadChatBinding(w.providerRoot()).Conversation != shown {
			return control.SessionReply{}, fmt.Errorf("%w: the open conversation changed, refresh the list", model.ErrConflict)
		}
		return w.conversationOperation(ctx, target, request, op)
	}
	c.Resume = func(ctx context.Context, shown, target, request string) (control.SessionReply, error) {
		return from(ctx, shown, target, request, control.ResumeSession{})
	}
	c.Back = func(ctx context.Context, shown string, before control.Ref, request string) (control.SessionReply, error) {
		return from(ctx, shown, shown, request, control.RewindSession{Turn: before})
	}
	c.Messages = func(ctx context.Context, conversation string) ([]webboard.PastMessage, error) {
		return pastMessages(func(op control.SessionOperation) (control.SessionReply, error) {
			return w.conversationOperation(ctx, conversation, "", op)
		})
	}
	return c
}
