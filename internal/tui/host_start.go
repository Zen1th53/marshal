package tui

import "os"

// NewConversationEnv is "1" for a host that must not go on with the saved
// conversation: a program of an earlier Marshal may still be in it. The host
// removes the variable; the conversation stays in the provider's own history.
const NewConversationEnv = "MARSHAL_HOST_NEW_CONVERSATION"

// beginNewChatIfAsked makes the next chat a new conversation when the terminal
// that started this host asked for that.
func (w *Workspace) beginNewChatIfAsked() error {
	asked := os.Getenv(NewConversationEnv) == "1"
	_ = os.Unsetenv(NewConversationEnv)
	if !asked {
		return nil
	}
	return forgetChatConversation(w.providerRoot())
}

// HostNotice tells the owner of an open Board what happened to its host.
func (w *Workspace) HostNotice(text string) {
	w.memoryAnswer(text, true)
	w.requestRepaint()
}

// markPaused keeps the owner's Stop on a panel that was read again from the
// stored run, which does not know it. Without it the card with Continue goes.
func (m *marshalSession) markPaused(p *MarshalPanel) *MarshalPanel {
	p.Board.Run.UserPaused = m.pausedFor(p.RunID)
	return p
}
