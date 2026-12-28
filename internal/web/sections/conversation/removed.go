package conversation

import "slices"

const notRemoved = "This message cannot be brought back any more."

// removed is the message that the user took out of what waits last, so that one press
// can bring it back as it was.
type removed struct {
	id, next string // next is the one that stood behind it
	message  Queued
}

// bringBack puts a removed message where every window sees it again. When it would go
// out at once, its words are given back for the message box instead.
func (c *Chat) bringBack(t *talk, id string) reply {
	c.mu.Lock()
	r, kept := t.removed, t.kept
	if r == nil || r.id != id {
		c.mu.Unlock()
		return refused(notRemoved)
	}
	t.removed = nil
	m := r.message
	if m.Held || !c.busy(t) {
		t.discuss = t.discuss || m.Discuss && t.second != nil
		c.mu.Unlock()
		out := reply{Status: "done", Message: m.Text}
		if len(m.Files) > 0 || m.About != "" {
			out.Text = "Its words are in the message box. What went with it has to be added again."
		}
		return out
	}
	with := goods{files: m.Files, name: m.About, who: m.Who, discuss: m.Discuss}
	for _, a := range c.about {
		if a.turn == nil && a.in(t) && a.text == m.Text {
			with.about, with.name = a.about, a.name
		}
	}
	why, _ := c.share(t, m.Text, with)
	c.mu.Unlock()
	if why != "" {
		c.mu.Lock()
		t.removed = r
		c.mu.Unlock()
		return refused(why)
	}
	c.readQueue(t)
	c.mu.Lock()
	all := slices.Clone(t.shared)
	c.mu.Unlock()
	if n := len(all); n > 1 && slices.ContainsFunc(all[:n-1], func(q Queued) bool { return q.ID == r.next }) && all[n-1].Text == m.Text {
		_ = c.needs.Queue.Move(kept, all[n-1].ID, r.next) // at the end it waits all the same
		c.readQueue(t)
	}
	c.changed()
	return done()
}
