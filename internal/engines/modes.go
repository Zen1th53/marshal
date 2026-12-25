package engines

import (
	"context"
	"os"

	"github.com/Zen1th53/marshal/internal/engines/played"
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
func (h *Head) offers(who key, folder string, from session.Modes) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, known := h.modes[who]; len(from.List) == 0 || known && folder == h.needs.AdapterFolder {
		return
	}
	if h.modes == nil {
		h.modes = map[key]Modes{}
	}
	m := modes(from, true)
	m.Now = ""
	h.modes[who] = m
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
		return modes(now, true), failure(err, one.who)
	}
	return modes(now, true), nil
}

// ChangesFreely reports whether an engine changes files in one of its permission modes
// without asking. A mode that is not known counts as one that asks, and so does a permission
// profile of the user's own. It asks no engine, returns at once and can be called while a
// session tells something.
func (h *Head) ChangesFreely(engine, mode string) bool {
	if engine == playedEngine {
		return played.Free(os.Getenv(playedVariable), mode)
	}
	return session.Free(engine, mode)
}

func advice(engine string, m Modes) Advice {
	var known session.Modes
	for _, one := range m.List {
		known.List = append(known.List, session.Choice{ID: one.ID, Name: one.Name})
	}
	can, line := session.Advice(engine, known)
	return Advice{Can: can, Sure: can, Line: line}
}
