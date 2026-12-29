package terminal

// nextOf is what a message goes to.
func nextOf(m Message) Next {
	return Next{Conversation: m.Conversation, Second: m.Second,
		Lead: Choice{EngineID: m.Engine, ModelID: m.Model, Effort: m.Effort, Permission: m.Permission}}
}

// getReady tells what the next message goes to when that is not what was told last. It is
// called before each painting, so no place that changes a choice has to think of it. While a
// reply is coming its engine is at work, and what is chosen then is told at the end.
//
// Of a new conversation only what the user has chosen here is told. The rest came from
// Marshal, or is still on its way from there, and would take the place of what another window
// has chosen since.
func (w *window) getReady() {
	if w.needs.GetReady == nil {
		return
	}
	next := nextOf(w.withChoice(Message{Conversation: w.main.conversation}))
	if w.stillFresh() {
		w.next = next
		return
	}
	if next == w.next || w.ahead || w.busy || w.main.turn != nil || w.removalPending() {
		return
	}
	w.next, w.ahead = next, true
	w.later(func() func() {
		w.needs.GetReady(w.ctx, next)
		return func() { w.ahead = false }
	})
}
