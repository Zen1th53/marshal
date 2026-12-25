package conversation

// outgoing is what a message of t goes out with, whether it is sent now or only made ready
// for: whoever opens the engine early opens the one that the message then asks for. It
// needs mu.
func (c *Chat) outgoing(t *talk) Message {
	e := c.engineOf(t)
	m := Message{Conversation: t.kept, Mode: c.modeOf(t, e)}
	m.Engine, m.Model, m.Effort = c.settled(t)
	return m
}

// choice tells one conversation and what is chosen in it from another. What the engine
// told of itself is not in it: that fills up a choice and is none.
type choice struct {
	talk                        *talk
	engine, model, effort, mode string
	second                      Voice
}

// chosenIn needs mu.
func (c *Chat) chosenIn(t *talk) choice {
	now := choice{talk: t, engine: c.engineOf(t).ID, model: t.model, effort: t.effort}
	if m, known := t.modes[now.engine]; known && m.next {
		now.mode = m.id
	} else if !known && len(t.turns) == 0 {
		now.mode = c.start.modes[now.engine]
	}
	if s := t.second; s != nil {
		now.second = Voice{Engine: s.engine, Model: s.model, Effort: s.effort}
	}
	return now
}

// readier tells Needs.GetReady what is chosen in the open conversation, each time that it
// is something else. It works beside the page, one after the other: of choices that
// follow each other quickly only the last one is told.
func (c *Chat) readier() {
	defer c.running.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.choosing:
		}
		if m, fresh := c.toReady(); fresh {
			c.needs.GetReady(m)
		}
	}
}

// toReady is false while there is nothing new, or while it is not certain yet: a reply
// runs, the choice is being kept, or a copy is being opened. What ends that calls changed.
func (c *Chat) toReady() (m Message, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.open
	now := c.chosenIn(t)
	if now.engine == "" || now == c.readied || c.copying || t.pairing || c.replying[t] {
		return m, false
	}
	// What nobody chose is not told: at the start, and when only the usual one changes.
	// It would take the place of what was chosen in another window.
	usual := !t.picked && len(t.turns) == 0 && t.kept == "" && (c.readied.talk == nil || c.readied.talk == t)
	c.readied = now
	if usual {
		return m, false
	}
	m = c.outgoing(t)
	c.addTwo(t, &m, goods{})
	m.Who = ""
	return m, true
}
