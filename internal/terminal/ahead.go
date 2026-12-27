package terminal

// nextOf is what a message goes to.
func nextOf(m Message) Next {
	return Next{Conversation: m.Conversation, Second: m.Second,
		Lead: Choice{EngineID: m.Engine, ModelID: m.Model, Effort: m.Effort, Permission: m.Permission}}
}

// getReady tells what the next message goes to when that is not what was told last. It is
// called before each painting, so no place that changes a choice has to think of it. While a
// reply is coming its engine is at work, and what is chosen then is told at the end.
func (w *window) getReady() {
	if w.needs.GetReady == nil || w.ahead || w.busy || w.main.turn != nil || w.removalPending() {
		return
	}
	next := nextOf(w.withChoice(Message{Conversation: w.main.conversation}))
	if next == w.next {
		return
	}
	w.next, w.ahead = next, true
	w.later(func() func() {
		w.needs.GetReady(w.ctx, next)
		return func() { w.ahead = false }
	})
}
