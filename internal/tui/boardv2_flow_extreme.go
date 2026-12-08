//go:build !governed

package tui

// chatDecisions counts the build decisions handed to the Marshal chat that
// it has not answered: blocked ones wait for the owner's unsent chat text to
// be sent or cleared; the rest wait for the Marshal.
func (w *Workspace) chatDecisions() (blocked, waiting int) {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	for _, p := range w.permissions.build.pending {
		if p == nil || p.answer != nil {
			continue
		}
		if p.blocked && !p.delivered {
			blocked++
		} else {
			waiting++
		}
	}
	return blocked, waiting
}
