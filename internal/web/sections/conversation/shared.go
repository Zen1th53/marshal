package conversation

import (
	"hash/crc32"
	"slices"
	"strings"
	"time"
)

const queueEvery = time.Second

// revision tells one text of a message from another.
func (m Queued) revision() int { return int(crc32.ChecksumIEEE([]byte(m.Text))) }

func (m Queued) same(other Queued) bool {
	return m.ID == other.ID && m.Text == other.Text && m.Held == other.Held && m.About == other.About && m.Who == other.Who && m.Discuss == other.Discuss && slices.Equal(m.Files, other.Files)
}

// watchQueue reads what waits in the open conversation until the window closes.
func (c *Chat) watchQueue() {
	defer c.running.Done()
	tick := time.NewTicker(queueEvery)
	defer tick.Stop()
	for {
		c.mu.Lock()
		t := c.open
		c.mu.Unlock()
		c.readQueue(t)
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
		case <-tick.C:
		}
	}
}

// readQueue asks outside, so it is called without mu.
func (c *Chat) readQueue(t *talk) {
	c.mu.Lock()
	kept := t.kept
	c.mu.Unlock()
	if kept == "" {
		return
	}
	all, err := c.needs.Queue.List(kept)
	if err != nil {
		return // what was known stays: it is asked again soon
	}
	c.mu.Lock()
	same := slices.EqualFunc(all, t.shared, Queued.same)
	t.shared = all
	c.mu.Unlock()
	if !same {
		c.changed()
	}
}

// share puts a message where every window sees it. It needs mu, and lets go of it
// while it asks outside.
func (c *Chat) share(t *talk, text string, with goods) (why string, waits bool) {
	if t.kept == "" {
		return "The reply has only just begun. Send this again in a moment.", false
	}
	engine, model, effort := c.settled(t)
	m := Message{Conversation: t.kept, Text: text, About: with.about, AboutName: with.name, Files: with.files, Engine: engine, Model: model, Effort: effort, Mode: c.modeOf(t, c.engineOf(t))}
	c.addTwo(t, &m, with)
	c.mu.Unlock()
	err := c.needs.Queue.Add(m)
	c.mu.Lock()
	if err != nil {
		return err.Error(), false
	}
	if with.about != "" {
		c.about = last(append(c.about, &aboutSent{talk: t, text: text, name: with.shownName(), about: with.about, sent: time.Now()}))
	}
	t.queued = last(append(t.queued, strings.TrimSpace(text)))
	c.nudge()
	return "", true
}

// queueShared answers what the user does with messages that every window sees.
func (c *Chat) queueShared(t *talk, q request) reply {
	if q.Action == "bring-back" {
		return c.bringBack(t, q.Message)
	}
	c.readQueue(t)
	c.mu.Lock()
	kept, all := t.kept, slices.Clone(t.shared)
	c.mu.Unlock()
	at := slices.IndexFunc(all, func(m Queued) bool { return m.ID == q.Message })
	if q.Action != "continue" {
		if at < 0 {
			return refused("This message does not wait any more.")
		}
		if q.Action != "text" && all[at].revision() != q.Revision {
			return refused("This message has changed since then. Look at it again.")
		}
	}
	var err error
	switch q.Action {
	case "text":
		return reply{Status: "done", Message: all[at].Text, Revision: all[at].revision()}
	case "edit":
		if strings.TrimSpace(q.Text) == "" {
			return refused("Write a message first, or remove this one.")
		}
		err = c.needs.Queue.Edit(kept, q.Message, all[at].Text, q.Text)
		c.mu.Lock()
		for _, a := range c.about {
			if err == nil && a.turn == nil && a.in(t) && a.text == all[at].Text {
				a.text = q.Text
			}
		}
		if i := slices.Index(t.queued, strings.TrimSpace(all[at].Text)); err == nil && i >= 0 {
			t.queued[i] = strings.TrimSpace(q.Text)
		}
		c.mu.Unlock()
	case "move":
		// The two stand beside each other: the later one goes before the other.
		err = c.needs.Queue.Move(kept, q.Next, q.Message)
	case "remove":
		if err = c.needs.Queue.Remove(kept, q.Message); err == nil {
			next := ""
			if at+1 < len(all) {
				next = all[at+1].ID
			}
			c.mu.Lock()
			t.removed = &removed{id: q.Message, next: next, message: all[at]}
			c.mu.Unlock()
		}
	case "continue":
		err = c.needs.Queue.GoOn(kept)
	case "send-now":
		err = c.needs.Queue.SendNow(kept, q.Message)
	}
	c.readQueue(t)
	c.changed()
	return failure(err)
}

// decide sends the message of a cut off turn again, or lets it be.
func (c *Chat) decide(t *talk, q request) reply {
	c.mu.Lock()
	kept, turn := t.kept, t.cutOff
	c.mu.Unlock()
	if turn == "" || turn != q.Message || c.needs.SendAgain == nil || c.needs.Leave == nil {
		return refused("This is settled already.")
	}
	does := c.needs.SendAgain
	if q.Action == "arrived" {
		does = c.needs.Leave
	}
	if err := does(kept, turn); err != nil {
		// Another window can have settled it: then the card goes.
		if c.needs.Follow == nil || !c.followOther(t) {
			c.catchUp(t, nil, func() {})
		}
		return refused(err.Error())
	}
	// The conversation is read anew: the turn can go on under its own ID.
	why := c.resume(kept)
	if q.Action == "send-again" {
		c.mu.Lock()
		if last := c.open.last(); last != nil && c.open.kept == kept {
			last.followed = false // it was sent from here
		}
		c.mu.Unlock()
		c.changed()
	}
	return outcome(why)
}
