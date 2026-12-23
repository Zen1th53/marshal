//go:build governed

package tui

// chatDecisions counts build decisions waiting on the Marshal chat; the
// default edition hands none to it.
func (w *Workspace) chatDecisions() int { return 0 }
