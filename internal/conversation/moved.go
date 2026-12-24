package conversation

import "errors"

var errNotMoved = errors.New("The mode does not belong to the last message.")

// ModeMoved says that the engine itself put the open session of a conversation
// into another of its permission modes while no reply runs. The next message
// goes on in it, it is saved with the last turn, and every window hears NewsMode.
//
// It returns false when it did nothing: a turn runs, which has to tell it as
// ModeChanged, or no session of the conversation is open. After a turn that was
// just ending it can be called again when NewsEnded comes. It does not call out,
// but it saves, and it can be called from any goroutine.
func (h *Head) ModeMoved(conversation, mode string) bool {
	if mode == "" {
		return false
	}
	// A turn begins and ends under this lock, so none can use the session meanwhile.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.running[conversation] != nil {
		return false
	}
	turn, before := "", ""
	err := h.changeLast(conversation, func(t *Turn) error {
		if t.ModeUnknown || !h.sessions.Moved(conversation, t.Engine, mode) {
			return errNotMoved
		}
		turn, before = t.ID, t.PermissionMode
		t.PermissionMode = mode
		return nil
	})
	if err != nil {
		return false
	}
	if before != mode {
		h.board.Moves(conversation, turn, mode)
	}
	return true
}
