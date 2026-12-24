package work

import "context"

// Changed signals that something of what is read here is different now, whoever did it and
// in whichever window: a start or an end, a question or its answer, a result that was
// accepted or declined, a limit, a pause, a wait, a review, a test, a task or the goal. It
// does not say what, so read again what you show. Signals that are not taken become one.
// Each window calls it for itself, before it reads for the first time. The channel is
// closed when ctx ends. What another Marshal does in the same project is not signalled.
func (h *Head) Changed(ctx context.Context) <-chan struct{} {
	bell := make(chan struct{}, 1)
	h.listening.Lock()
	h.bells[bell] = true
	h.listening.Unlock()
	context.AfterFunc(ctx, func() {
		h.listening.Lock()
		defer h.listening.Unlock()
		delete(h.bells, bell)
		close(bell)
	})
	return bell
}

// changed never waits, so it can be called under any lock but its own.
func (h *Head) changed() {
	h.listening.Lock()
	defer h.listening.Unlock()
	for bell := range h.bells {
		ring(bell)
	}
}

// put saves a record that a window shows. The steps of a worker are not saved with it:
// they are saved when they are read, and a listener that reads would never come to rest.
func (h *Head) put(r Record) error {
	err := h.needs.Store.Save(r)
	if err == nil {
		h.changed()
	}
	return err
}
