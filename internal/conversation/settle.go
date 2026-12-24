package conversation

import "cmp"

// settle fills in what the message left open: an existing conversation goes on
// as in its last turn, so that a changed setting does not move it to another
// engine or model, and a new one begins as Needs.Start says. A model is taken
// over only for its own engine and an effort only for its own model. Whether
// file changes are asked for is not a matter of the conversation: there the
// present setting comes first. The error is a sentence the user can read.
func (h *Head) settle(m Message, isNew bool) (Message, error) {
	if m.Engine != "" && m.Model != "" && m.Effort != "" && m.FileChanges != "" {
		return m, nil
	}
	var start, base EngineChoice
	if h.needs.Start != nil {
		start = h.needs.Start()
	}
	if !isNew {
		c, err := h.Open(m.Conversation)
		if err != nil {
			return m, err
		}
		if n := len(c.Turns); n > 0 {
			last := c.Turns[n-1]
			base = EngineChoice{Engine: last.Engine, Model: last.Model, Effort: last.Effort, FileChanges: last.FileChanges}
		}
	}
	changes := cmp.Or(m.FileChanges, start.FileChanges, base.FileChanges, ChangesFree)
	if base.Engine == "" {
		base = start
	}
	m.Engine = cmp.Or(m.Engine, base.Engine)
	if m.Engine == base.Engine {
		m.Model = cmp.Or(m.Model, base.Model)
		if m.Model == base.Model {
			m.Effort = cmp.Or(m.Effort, base.Effort)
		}
	}
	m.FileChanges = changes
	return m, nil
}
