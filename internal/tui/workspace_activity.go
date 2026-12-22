package tui

import "strings"

// RecordActivity records activity into workspace state and triggers a redraw if interactive.
//
// It is the background channel: on the Board the message becomes one
// Activity line (the whole text a click away) and never opens the ANSWER
// overlay or replaces the footer, which answer only what the operator did.
func (w *Workspace) RecordActivity(msg string) {
	msg = stripMarkdownEmphasis(hideMarshalProtocol(providerDiagnostic(msg, nil)))
	// Consecutive reroutes of the same provider pair within a minute collapse
	// into one line ("… I moved 2 tasks to …"); the newest entry is replaced
	// in place (board_quota.go).
	if collapsed, prev, ok := w.collapseReroute(msg); ok {
		w.mu.Lock()
		if w.state.LastOutput != "" && strings.HasSuffix(w.state.LastOutput, prev) {
			w.state.LastOutput = strings.TrimSuffix(w.state.LastOutput, prev) + collapsed
		}
		w.mu.Unlock()
		w.requestRepaint()
		return
	}
	msg = ownerWords(msg)
	w.addNote(msg, false)
	w.mu.Lock()
	if w.state.LastOutput != "" {
		w.state.LastOutput += "\n" + msg
	} else {
		w.state.LastOutput = msg
	}
	w.state.LastOutput = activityTail(w.state.LastOutput)
	w.mu.Unlock()
	w.requestRepaint()
}
