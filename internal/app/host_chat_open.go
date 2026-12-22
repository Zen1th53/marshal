package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// HostChatOpener opens the Marshal's conversation for a terminal that cannot
// start a provider itself. An empty conversation asks for a new one, any other
// is continued. It returns the conversation that is open then.
type HostChatOpener func(ctx context.Context, conversation string) (HostConversation, error)

// BindChatOpener installs the opener of the Board that this host serves.
func (h *ExecutionHost) BindChatOpener(open HostChatOpener) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.chatOpener != nil || open == nil {
		return model.ErrUnavailable
	}
	h.chatOpener = open
	return nil
}

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, _ control.SessionCommand, op control.NewSession) (control.SessionReply, error) {
		if op.Provider != "" {
			return control.SessionReply{}, fmt.Errorf("%w: choose the Marshal's provider first, then open its conversation", model.ErrUnavailable)
		}
		return h.openChatForClient(ctx, "")
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, _ control.ResumeSession) (control.SessionReply, error) {
		return h.openChatForClient(ctx, c.Session)
	})
}

func (h *ExecutionHost) openChatForClient(ctx context.Context, conversation string) (control.SessionReply, error) {
	h.mu.Lock()
	open := h.chatOpener
	h.mu.Unlock()
	if open == nil {
		return control.SessionReply{}, fmt.Errorf("%w: this Marshal host opens no conversation", model.ErrUnavailable)
	}
	c, err := open(ctx, conversation)
	if err != nil {
		return control.SessionReply{}, err
	}
	running := true
	return control.SessionReply{Session: &control.SessionEntry{Session: control.Ref(c.ID), Provider: control.Ref(c.Provider), UpdatedAt: c.At, Open: &running}}, nil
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
