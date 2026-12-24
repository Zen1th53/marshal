package conversation

import (
	"maps"
	"strings"
	"time"
)

// copy makes a new conversation from another one and opens it. With a turn of the
// open conversation it goes back to before that turn: its message comes back for
// the message box.
func (c *Chat) copy(target, turn string) reply {
	if c.needs.Copy == nil {
		return refused("This is not offered here.")
	}
	from, before := c.keptID(target), ""
	if turn != "" {
		var why string
		if before, why = c.keptTurnID(target, from, turn); why != "" {
			return refused(why)
		}
	}
	if from == "" {
		return refused("Nothing was said in this conversation yet.")
	}
	c.mu.Lock()
	left := c.open
	open := left.page == target && left.engine != ""
	engine, model, effort, chosen, leveled, modes := left.engine, left.model, left.effort, left.chosen, left.leveled, maps.Clone(left.modes)
	c.mu.Unlock()
	made, err := c.needs.Copy(from, before)
	if err != nil {
		return refused(err.Error())
	}
	if why := c.resume(made.ID); why != "" {
		return refused(why)
	}
	// Going back changes what was said, not who answers and what it may do.
	c.mu.Lock()
	if open {
		t := c.open
		t.engine, t.model, t.effort, t.chosen, t.leveled, t.modes, t.picked = engine, model, effort, chosen, leveled, modes, true
	} else {
		c.open.goOn(made.GoesOn)
	}
	c.mu.Unlock()
	c.changed()
	out := done()
	if turn == "" {
		return out
	}
	out.Message = made.Text
	out.Text = "This is a new conversation. The one before stays under Conversations, and no file was changed back."
	if len(made.Files) > 0 {
		out.Text += " Attach again what went with your message: " + strings.TrimPrefix(with(made.Files), " · With ") + "."
	}
	return out
}

// goOn takes over what a conversation goes on with. It needs the mu of the Chat.
func (t *talk) goOn(s GoesOn) {
	if s.Engine == "" {
		return
	}
	t.engine, t.model, t.effort, t.picked = s.Engine, s.Model, s.Effort, true
	t.chosen, t.leveled = s.Model != "", s.Effort != ""
	if s.Mode != "" {
		t.heard(s.Engine, s.Mode)
	}
}

// keptTurnID is the kept ID of a turn of the open conversation. One that was sent in
// this window learns it only when the conversation is read again.
func (c *Chat) keptTurnID(page, kept, id string) (string, string) {
	const unknown = "This message cannot be gone back to now. Open the conversation again under Conversations."
	c.mu.Lock()
	at, words, count := -1, "", 0
	if c.open.page == page {
		count = len(c.open.turns)
		for i, r := range c.open.turns {
			if r.id != id {
				continue
			}
			if r.kept != "" {
				c.mu.Unlock()
				return r.kept, ""
			}
			at, words = i, r.prompt
		}
	}
	c.mu.Unlock()
	if at < 0 || kept == "" {
		return "", unknown
	}
	turns, err := c.needs.Open(kept)
	if err != nil {
		return "", err.Error()
	}
	if len(turns) != count || turns[at].Text != words || turns[at].ID == "" {
		return "", unknown
	}
	return turns[at].ID, ""
}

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
	for _, t := range talks {
		row := map[string]any{"id": t.ID, "title": t.Title, "provider": t.Engine, "readOnly": true}
		if !t.Last.IsZero() {
			row["updatedAt"] = t.Last.Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	return reply{Status: "done", Sessions: rows, Notes: notes, Others: true}
}
