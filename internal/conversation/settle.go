package conversation

import "cmp"

// settle fills in what the message left open: an existing conversation goes on
// as in its last turn, so that a changed setting does not move it to another
// engine or model, and a new one begins as Needs.Start says. A model is taken
// over only for its own engine and an effort only for its own model, and an
// account only for its own engine. The
// permission mode also stays only with its engine; for another one, and in a new
// conversation, it is what Needs.StartMode says. Whether
// file changes are asked for is not a matter of the conversation: there the
// present setting comes first. Both errors are sentences the user can read: with
// noMode everything but the permission mode is settled.
func (h *Head) settle(m Message, isNew bool) (settled Message, noMode, err error) {
	if m.Engine != "" && m.Model != "" && m.Effort != "" && m.Account != "" && m.PermissionMode != "" && m.FileChanges != "" {
		return m, nil, nil
	}
	var start, base EngineChoice
	goesOn := false
	if h.needs.Start != nil {
		start = h.needs.Start()
	}
	if !isNew {
		c, err := h.Open(m.Conversation)
		if err != nil {
			return m, nil, err
		}
		if n := len(c.Turns); n > 0 {
			last := c.Turns[n-1]
			goesOn = last.Engine != "" && !last.ModeUnknown
			base = EngineChoice{Engine: last.Engine, Account: last.Account, Model: last.Model, Effort: last.Effort, FileChanges: last.FileChanges, PermissionMode: last.PermissionMode}
		}
	}
	changes := cmp.Or(m.FileChanges, start.FileChanges, base.FileChanges, ChangesFree)
	if base.Engine == "" {
		base = start
	}
	m.Engine = cmp.Or(m.Engine, base.Engine)
	if m.Engine == base.Engine {
		m.Account = cmp.Or(m.Account, base.Account)
		m.Model = cmp.Or(m.Model, base.Model)
		if m.Model == base.Model {
			m.Effort = cmp.Or(m.Effort, base.Effort)
		}
	}
	if m.PermissionMode == "" {
		if goesOn && m.Engine == base.Engine {
			m.PermissionMode = base.PermissionMode
		} else if h.needs.StartMode != nil && m.Engine != "" {
			if m.PermissionMode, noMode = h.needs.StartMode(m.Engine); noMode != nil {
				m.PermissionMode = ""
			}
		}
	}
	m.FileChanges = changes
	return m, noMode, nil
}
