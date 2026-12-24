package conversation

import "errors"

var errNotMoved = errors.New("The mode does not belong to the last message.")

// ModeMoved says that the engine itself put the open session of a conversation
// into another of its permission modes while no reply runs. It is saved with the
// last turn, every window hears NewsMode, and the next message goes on in it. A
// message that names a mode still sets that one, so a window that names one with
// each message has to take the new mode over from the news.
//
// It returns false when it did nothing: a turn runs, which has to tell it as
// ModeChanged, no session of the conversation is open, or it was not saved. After a turn that was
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
	var saved Turn
	knew, moved := "", false // what the session was in, as far as it was known
	err := h.changeLast(conversation, func(t *Turn) error {
		if t.ModeUnknown {
			return errNotMoved
		}
		if knew, moved = h.sessions.Moved(conversation, t.Engine, mode); !moved {
			return errNotMoved
		}
		saved = *t
		t.PermissionMode = mode
		return nil
	})
	if err != nil {
		if moved { // it was not saved, so the reply has to tell it
			h.sessions.Moved(conversation, saved.Engine, knew)
		}
		return false
	}
	if saved.PermissionMode != mode {
		h.board.Moves(conversation, saved.ID, mode)
	}
	return true
}
