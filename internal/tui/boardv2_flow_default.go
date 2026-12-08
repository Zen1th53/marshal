//go:build governed

package tui

// chatDecisions counts build decisions waiting on the Marshal chat; the
// default edition hands none to it.
func (w *Workspace) chatDecisions() (blocked, waiting int) { return 0, 0 }
