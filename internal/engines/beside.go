package engines

import (
	"context"

	"github.com/Zen1th53/marshal/internal/engines/models"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// What somebody waits for goes first: the list of models is learned beside it, and not
// before it.

// coming are the sessions of one engine that are being opened for somebody.
type coming struct {
	many int
	none chan struct{} // closed when there are none any more
}

// comes notes that a session is being opened for somebody, until it is called back.
func (h *Head) comes(engine string) (came func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.coming == nil {
		h.coming = map[string]*coming{}
	}
	c := h.coming[engine]
	if c == nil {
		c = &coming{none: make(chan struct{})}
		h.coming[engine] = c
	}
	c.many++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if c.many--; c.many == 0 {
			delete(h.coming, engine)
			close(c.none)
		}
	}
}

// letPass waits until no session of an engine is being opened for somebody.
func (h *Head) letPass(ctx context.Context, engine string) error {
	h.mu.Lock()
	c := h.coming[engine]
	h.mu.Unlock()
	if c == nil {
		return nil
	}
	select {
	case <-c.none: // one that comes after it does not count, so that this has an end
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// lists is the book of the models.
func (h *Head) lists() *models.Book {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.book == nil {
		h.book = &models.Book{Open: h.source}
	}
	return h.book
}

// told keeps the models that a session told at its opening, for Engine.Soon. What its order
// or an earlier conversation brought with it is not what is usual.
func (h *Head) told(who key, o session.Order, talk *session.Session) {
	list := models.Start(source{open: &open{talk: talk}})
	if o.Effort != "" || o.Resume != "" {
		for i := range list.Models {
			list.Models[i].Effort = ""
		}
	}
	if o.Model != "" || o.Resume != "" {
		list.Current = ""
	}
	h.lists().Tell(who.String(), list)
}

// usualEffort is the effort that a model of an account takes by itself, or "" while that is
// not known.
func (h *Head) usualEffort(who key, model string) string {
	list := h.lists().Last(who.String())
	if !list.Read {
		list = h.lists().Soon(who.String())
	}
	for _, m := range list.Models {
		if m.ID == model {
			return m.Effort
		}
	}
	return ""
}

// SetModel changes the model and the effort of an open session between two messages, which
// takes no new start of the engine. Both are IDs as in Order, and "" is what an Order
// without them takes. Afterwards the session is as if it had been opened with them, in the
// permission mode that it was in; a model can lack that one, so what holds is returned.
//
// A change that comes while another one of the model or the mode runs follows after it. A
// message that is sent before it has returned fails, so wait for it. It is not called while
// a reply runs: then it fails and changes nothing. After any other failure the session can
// be set to anything: close it and open another one.
func (h *Head) SetModel(ctx context.Context, s Session, model, effort string) (Modes, *Failure) {
	one := h.find(s)
	if one == nil {
		return Modes{}, &Failure{Text: notOpen}
	}
	now, err := one.talk.SetModel(ctx, model, effort, func(model string) string { return h.usualEffort(one.who, model) })
	if err != nil {
		return modes(now, true), failure(err, one.who)
	}
	return modes(now, true), nil
}
