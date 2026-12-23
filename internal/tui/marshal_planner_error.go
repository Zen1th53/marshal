package tui

func (w *Workspace) plannerPaneError() string {
	c := &w.chatBinding
	c.mu.Lock()
	defer c.mu.Unlock()
	if w.followsHost() {
		return firstNonEmpty(w.attached.now().Faults.Chat, c.failure)
	}
	return c.failure
}
