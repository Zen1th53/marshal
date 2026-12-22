package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// HostChatOpener opens the Marshal's conversation, because the Board prepares
// its launch. An empty conversation asks for a new one, or with last for the one
// that was open last; any other is continued, and EarlierConversation finds it. It returns the conversation that is open then.
type HostChatOpener func(ctx context.Context, conversation string, last bool) (HostConversation, error)

// BindChatOpener installs the opener of the Board that this host serves. A Board
// that takes over from another one replaces its opener.
func (h *ExecutionHost) BindChatOpener(open HostChatOpener) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || open == nil {
		return model.ErrUnavailable
	}
	h.chatOpener = open
	return nil
}

func (h *ExecutionHost) openMarshalChat(ctx context.Context, conversation string, last bool) (*control.SessionEntry, error) {
	h.mu.Lock()
	open := h.chatOpener
	h.mu.Unlock()
	if open == nil {
		return nil, fmt.Errorf("%w: this Marshal host opens no conversation", model.ErrUnavailable)
	}
	c, err := open(ctx, conversation, last)
	if err != nil {
		return nil, err
	}
	return h.opened(ctx, c.ID)
}

// Blank reports that nothing was said in the conversation and nothing waits.
func (v *HostChat) Blank(ctx context.Context) bool {
	waiting, err := v.session.queue.Open(ctx)
	return err == nil && len(waiting) == 0 && v.session.transcript.blank()
}

func (t *SessionTranscript) blank() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.turns) == 0
}
