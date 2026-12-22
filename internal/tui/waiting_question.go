package tui

import (
	"strings"
	"time"
)

// stopQuestionOpen reports whether the stop question still waits for its key
// at at. While it does, the footer shows it (waitingQuestion).
func (w *Workspace) stopQuestionOpen(at time.Time) bool {
	return w.stopAsk.Load() && at.Sub(w.stopAskArm.at) <= stopAskWindow
}

// stopQuestion is the stop question with the key it was asked with.
func (w *Workspace) stopQuestion() string {
	if w.stopAskShift {
		return strings.ReplaceAll(stopAskNote, "Ctrl+X", "Shift+X")
	}
	return stopAskNote
}

// waitingQuestion is the footer question that waits for a key now, or "".
// It is read from the question itself, not from the last output: the notes of
// a running build and the results of other work arrive every second and must
// not replace what the next key answers. They show once it is answered.
func (w *Workspace) waitingQuestion() string {
	switch {
	case w.stopQuestionOpen(time.Now()):
		return w.stopQuestion()
	case w.typing.ask != nil:
		return w.typing.ask.prompt
	case w.paletteStop.command != "":
		return w.paletteStop.prompt
	case w.boardUI.decisionStop:
		return w.boardUI.stopPrompt
	}
	return ""
}
