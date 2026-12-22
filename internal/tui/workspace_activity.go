package tui

// RecordActivity records activity into workspace state and triggers a redraw if interactive.
//
// It is the background channel: on the Board the message becomes one
// Activity line (the whole text a click away) and never opens the ANSWER
// overlay or replaces the footer, which answer only what the operator did.
func (w *Workspace) RecordActivity(msg string) {
	msg = stripMarkdownEmphasis(hideMarshalProtocol(providerDiagnostic(msg, nil)))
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
