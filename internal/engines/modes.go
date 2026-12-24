package engines

import (
	"context"

	"github.com/Zen1th53/marshal/internal/engines/session"
)

func modes(from session.Modes, told bool) Modes {
	m := Modes{Usual: from.Usual, Now: from.Now, Told: told}
	for _, c := range from.List {
		m.List = append(m.List, Mode{ID: c.ID, Name: c.Name, About: c.About})
	}
	return m
}

// offers keeps the modes that a session told when it opened, for Engines. What was
// told in a project counts more than what was told in the folder of the adapters.
func (h *Head) offers(o Order, from session.Modes) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, known := h.modes[o.Engine]; len(from.List) == 0 || known && o.Folder == h.needs.AdapterFolder {
		return
	}
	if h.modes == nil {
		h.modes = map[string]Modes{}
	}
	m := modes(from, true)
	m.Now = ""
	h.modes[o.Engine] = m
}

// Modes are the permission modes of an open session, and the one that it is in.
func (h *Head) Modes(s Session) Modes {
	if one := h.find(s); one != nil {
		return modes(one.talk.Modes(), true)
	}
	return Modes{}
}

// SetMode puts an open session into another permission mode, also between two messages
// or during a reply. An engine can take another mode than the one asked for, so what
// holds afterwards is returned, also with a failure.
func (h *Head) SetMode(ctx context.Context, s Session, mode string) (Modes, *Failure) {
	one := h.find(s)
	if one == nil {
		return Modes{}, &Failure{Text: notOpen}
	}
	now, err := one.talk.SetMode(ctx, mode)
	if err != nil {
		return modes(now, true), failure(err)
	}
	return modes(now, true), nil
}
