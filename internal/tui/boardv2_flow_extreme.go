//go:build !governed

package tui

// chatDecisions counts the build decisions handed to the Marshal chat that it
// has not answered.
func (w *Workspace) chatDecisions() (waiting int) {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	for _, p := range w.permissions.build.pending {
		if p != nil && p.answer == nil {
			waiting++
		}
	}
	return waiting
}
