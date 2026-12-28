package conversation

import "github.com/Zen1th53/marshal/internal/conversation/session"

// Prepare opens the engine that a new conversation begins with, and with m.Second that of the
// second model too, so that its first message need not wait for them. m names what is chosen
// already; the rest is settled as for a message. It returns without waiting for the engine.
// Only one conversation is prepared at a time, and the next new one takes it; while one waits,
// Prepare does nothing. When the opening fails nothing is told: the first message then opens
// the engine itself and says what is wrong.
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
// runs nothing is done. A choice that is kept with SetVoices does this itself.
//
// Where two models are chosen, the second is made ready beside the lead, in the mode in which
// it only reads and plans. Where it is taken away, its session is closed.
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
	if err == nil {
		m, err = h.seated(m, true)
	}
	if noMode != nil || err != nil || m.Engine == "" {
		return
	}
	mode, two := h.secondMode(m)
	var adviser Replay
	if two {
		adviser = h.replay(m.Second.Engine)
	}
	policy := h.replay(m.Engine)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.prepared != "" && !follow {
		return
	}
	if h.prepared == "" {
		h.prepared = newID() // the engine's tools are told it
	}
	h.tidying.Go(h.sessions.Prepare(h.prepared, choiceOf(m, policy), m.PermissionMode, session.Resume{}))
	h.prepareSecond(h.prepared, m, adviser, two, mode, session.Resume{})
}

// secondMode is the mode to open the second model of a message in, and whether it may be
// opened at all.
func (h *Head) secondMode(m Message) (mode string, two bool) {
	if m.Second == nil || !h.Advising(m.Second.Engine).Possible {
		return "", false
	}
	return h.readingMode(m.Second.Engine), true
}

// prepareSecond makes the second model ready beside the lead, or closes the one that is not
// wanted any more. It needs mu, and no turn of the conversation may run.
func (h *Head) prepareSecond(conversation string, m Message, adviser Replay, two bool, mode string, from session.Resume) {
	if two {
		h.tidying.Go(h.seconds.Prepare(conversation, m.Second.choice(adviser), mode, from))
	} else {
		h.discardSecond(conversation)
	}
}

func (h *Head) discardSecond(conversation string) {
	if h.seconds.Has(conversation) {
		h.tidying.Go(h.seconds.Discard(conversation))
	}
}

// prepareOld is PrepareFor for a conversation that is there. It needs choosing.
func (h *Head) prepareOld(m Message) {
	c, err := h.open(m.Conversation)
	if err != nil {
		return
	}
	m, noMode, err := h.settle(m, false)
	if err == nil {
		m, err = h.seated(m, false)
	}
	if noMode != nil || err != nil || m.Engine == "" {
		return
	}
	m.Origin = c.Origin
	policy := h.replay(m.Engine)
	from := h.resume(c.Turns, originFor(policy, c.Origin), m, policy)
	if from.Copy { // each look would leave one more copy in the engine
		return
	}
	mode, two := h.secondMode(m)
	var adviser Replay
	if two {
		adviser = h.replay(m.Second.Engine)
	}
	second := session.Resume{}
	if two {
		second = h.resumeSecond(c.Turns, *m.Second, adviser)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.running[m.Conversation] != nil {
		return
	}
	if !h.sessions.Has(m.Conversation) {
		if h.looked != "" && h.looked != m.Conversation {
			h.tidying.Go(h.sessions.Discard(h.looked))
			h.discardSecond(h.looked)
		}
		h.looked = m.Conversation
	}
	h.tidying.Go(h.sessions.Prepare(m.Conversation, choiceOf(m, policy), m.PermissionMode, from))
	h.prepareSecond(m.Conversation, m, adviser, two, mode, second)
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
	h.closeSecond(id)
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
		h.discardSecond(looked)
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

// Without a revision even an open session has unknown history.
func sessionRevision(p Replay) string {
	if p.Revision == "" {
		return newID()
	}
	return p.Revision
}

func choiceOf(m Message, p Replay) session.Choice {
	return session.Choice{Revision: sessionRevision(p), Engine: m.Engine, Account: m.Account, Model: m.Model, Effort: m.Effort}
}

func (v Voice) choice(p Replay) session.Choice {
	return session.Choice{Revision: sessionRevision(p), Engine: v.Engine, Account: v.Account, Model: v.Model, Effort: v.Effort}
}

// readingMode is the mode in which an engine only reads and plans, or "" while its modes are
// not known.
func (h *Head) readingMode(engine string) string {
	mode, _ := least(h.needs.Engine.Reads(engine).Modes)
	return mode
}
