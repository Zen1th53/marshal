package conversation

import "github.com/Zen1th53/marshal/internal/conversation/session"

// Prepare opens the engine that a new conversation begins with, so that its first message
// need not wait for that. m names what is chosen already; the rest is settled as for a
// message. It returns without waiting for the engine. Only one session is prepared at a
// time, and the next new conversation takes it; while one waits, Prepare does nothing. When
// the opening fails nothing is told: the first message then opens the engine itself and says
// what is wrong.
func (h *Head) Prepare(m Message) {
	m.Conversation = ""
	h.prepareNew(m, false)
}

// PrepareFor makes the engine ready for the next message of a conversation, at the moment
// when a window knows where that message will go: when the user opens an earlier
// conversation, and when they choose an engine, a model or an effort. m is as for Take,
// without a text; what it leaves open is settled as for a message. It returns without waiting
// for the engine, and tells no failure, as Prepare. Calls have to come in the order of the clicks.
//
// Without m.Conversation it is for the next new conversation: the session that waits for that
// one is set to the choice, or replaced where the engine cannot do so.
//
// An earlier conversation goes on in the engine's own session of it. Of those that were only
// looked at, the last one keeps its session, and the one before is closed. Where a turn
// runs nothing is done. A choice that is kept with SetVoices, Swap or GoOnWithOne does this
// itself. Only the lead is made ready, not a second model.
//
// A permission mode that m names is left out: a waiting session has the one that is saved,
// because the message can come from another window, where nobody chose that mode. The message
// brings its own, which needs no new session.
func (h *Head) PrepareFor(m Message) {
	m.PermissionMode = ""
	if m.Conversation == "" {
		h.prepareNew(m, true)
		return
	}
	h.choosing.Lock() // so that no turn begins between what is read and what is done
	defer h.choosing.Unlock()
	h.prepareOld(m)
}

// prepareNew is Prepare. follow says that a session that waits already is to follow m.
func (h *Head) prepareNew(m Message, follow bool) {
	m.Before, m.Origin = nil, nil
	m, noMode, err := h.settle(m, true)
	if noMode != nil || err != nil || m.Engine == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.prepared != "" && !follow {
		return
	}
	if h.prepared == "" {
		h.prepared = newID() // the engine's tools are told it
	}
	h.tidying.Go(h.sessions.Prepare(h.prepared, choiceOf(m), m.PermissionMode, session.Resume{}))
}

// prepareOld is PrepareFor for a conversation that is there. It needs choosing.
func (h *Head) prepareOld(m Message) {
	c, err := h.Open(m.Conversation)
	if err != nil {
		return
	}
	m, noMode, err := h.settle(m, false)
	if noMode != nil || err != nil || m.Engine == "" {
		return
	}
	m.Origin = c.Origin
	from := h.resume(c.Turns, originOf(m, c.Turns), m)
	if from.Copy { // each look would leave one more copy in the engine
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.running[m.Conversation] != nil {
		return
	}
	if !h.sessions.Has(m.Conversation) {
		if h.looked != "" && h.looked != m.Conversation {
			h.tidying.Go(h.sessions.Discard(h.looked))
		}
		h.looked = m.Conversation
	}
	h.tidying.Go(h.sessions.Prepare(m.Conversation, choiceOf(m), m.PermissionMode, from))
}

// Unprepare closes the session that waits for the next new conversation, and reports whether
// there was one. What it was opened with, such as the account, may not be the user's choice
// any more. A session of an earlier conversation that got no message yet is opened anew.
func (h *Head) Unprepare() bool {
	h.renew()
	id := h.adopt()
	if id == "" {
		return false
	}
	h.sessions.Unprepare(id)
	h.sessions.Drop(id)
	return true
}

// renew opens the session of an earlier conversation anew that got no message yet.
func (h *Head) renew() {
	h.mu.Lock()
	looked := h.looked
	if h.closed {
		looked = ""
	}
	if looked != "" {
		h.tidying.Go(h.sessions.Discard(looked))
	}
	h.mu.Unlock()
	if looked != "" {
		h.PrepareFor(Message{Conversation: looked})
	}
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
