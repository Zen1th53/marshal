package conversation

import (
	"strings"
	"time"
)

// elsewhere lists the talks that were held with the engines themselves.
func (c *Chat) elsewhere() reply {
	if c.needs.Elsewhere == nil {
		return refused("This is not offered here.")
	}
	talks, notes, err := c.needs.Elsewhere(c.ctx)
	if err != nil {
		return refused(err.Error())
	}
	rows := []map[string]any{}
	asks := map[string]bool{}
	for _, t := range talks {
		row := map[string]any{"id": t.ID, "title": t.Title, "provider": t.Engine, "readOnly": true}
		if t.ID == "" && t.Ask != "" && c.needs.TakeUp != nil {
			row["ask"], asks[t.Ask] = t.Ask, true
		}
		if !t.Last.IsZero() {
			row["updatedAt"] = t.Last.Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	c.mu.Lock()
	c.asked = asks
	c.mu.Unlock()
	return reply{Status: "done", Sessions: rows, Notes: notes, Others: true}
}

// takeUp opens a talk that only its engine can read. It must have been listed.
func (c *Chat) takeUp(ask string) reply {
	c.mu.Lock()
	known, was := c.asked[ask], c.open
	c.mu.Unlock()
	if !known || c.needs.TakeUp == nil {
		return refused("This conversation is not in the list any more. Look for them again.")
	}
	id, note, err := c.needs.TakeUp(c.ctx, ask)
	if err != nil {
		return refused(err.Error())
	}
	c.mu.Lock()
	delete(c.asked, ask)
	// Meanwhile the user can have gone somewhere else.
	here := c.open == was
	if !here {
		note = strings.TrimSpace("The conversation that you asked for is under Conversations now. " + note)
	}
	if note != "" {
		c.notices = append(c.notices, note)
	}
	c.mu.Unlock()
	if !here {
		c.changed()
		return done()
	}
	return outcome(c.resume(id))
}
