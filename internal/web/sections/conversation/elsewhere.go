package conversation

import "time"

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
