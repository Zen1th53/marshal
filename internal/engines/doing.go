package engines

// work is what Marshal does to get an engine ready. Head.mu guards it.
type work struct {
	line    string
	running int // several can wait for one engine
}

// does notes that something is being done for an engine, until done is called. What
// says told last is forgotten with the last one.
func (h *Head) does(engine string) (done func()) {
	change := func(by int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.doing == nil {
			h.doing = map[string]work{}
		}
		now := h.doing[engine]
		if now.running += by; now.running == 0 {
			delete(h.doing, engine)
			return
		}
		h.doing[engine] = now
	}
	change(1)
	return func() { change(-1) }
}

// says keeps the line for Engine.Doing. It needs a does that is not over.
func (h *Head) says(engine, line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if now := h.doing[engine]; now.running > 0 {
		now.line = line
		h.doing[engine] = now
	}
}
