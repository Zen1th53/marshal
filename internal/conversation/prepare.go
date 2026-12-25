package conversation

import "github.com/Zen1th53/marshal/internal/conversation/session"

// Prepare opens the engine that a new conversation begins with, so that its first message
// need not wait for that. m names what is chosen already; the rest is settled as for a
// message. It returns without waiting for the engine. Only one session is prepared at a
// time, and the next new conversation takes it. When the opening fails nothing is told: the
// first message then opens the engine itself and says what is wrong.
func (h *Head) Prepare(m Message) {
	m.Conversation, m.Before, m.Origin = "", nil, nil
	m, noMode, err := h.settle(m, true)
	if noMode != nil || err != nil || m.Engine == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.prepared != "" {
		return
	}
	h.prepared = newID() // the engine's tools are told it
	h.tidying.Go(h.sessions.Prepare(h.prepared, choiceOf(m), m.PermissionMode))
}

// Unprepare closes the session that waits for the next new conversation, and reports whether
// there was one. What it was opened with, such as the account, may not be the user's choice
// any more.
func (h *Head) Unprepare() bool {
	id := h.adopt()
	if id == "" {
		return false
	}
	h.sessions.Unprepare(id)
	h.sessions.Drop(id)
	return true
}

// adopt gives a new conversation the id for which a session was prepared, or "".
func (h *Head) adopt() (id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id, h.prepared = h.prepared, ""
	return id
}

func choiceOf(m Message) session.Choice {
	return session.Choice{Engine: m.Engine, Account: m.Account, Model: m.Model, Effort: m.Effort, FileChanges: string(m.FileChanges)}
}
