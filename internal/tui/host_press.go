package tui

import (
	"errors"
	"sync/atomic"
	"time"
)

// latePress is the answer to a press that the host is still carrying out: it is
// neither done nor refused. Whoever marked the card as answered looks here
// later, because a refusal gives the card its keys back.
type latePress struct{ outcome atomic.Pointer[pressOutcome] }

type pressOutcome struct {
	text string
	err  error
}

func (*latePress) Error() string { return hostPressTakesLonger }

// stillInHost is the late press in err, or nil when the host has answered.
func stillInHost(err error) *latePress {
	var late *latePress
	errors.As(err, &late)
	return late
}

// sayPressFailed shows err after words, or only that the host is still at it.
func (w *Workspace) sayPressFailed(words string, err error) {
	if !w.sayStillInHost(err) {
		w.memoryAnswer(words+err.Error(), true)
	}
}

// sayHostPressFailed is sayPressFailed in the plain words of a command.
func (w *Workspace) sayHostPressFailed(err error) {
	if !w.sayStillInHost(err) {
		w.memoryAnswer(plainCommandError("That", err), true)
	}
}

func (w *Workspace) sayStillInHost(err error) bool {
	late := stillInHost(err)
	// An answer that came meanwhile has been shown already.
	if late != nil && late.outcome.Load() == nil {
		w.memoryAnswer(late.Error(), false)
	}
	return late != nil
}

// hostUndoAsks is how long the question about the undo stays open.
const hostUndoAsks = 30 * time.Second

// undoAsked reports whether this window asks about the undo of the card with key.
func (s *attachedState) undoAsked(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.undo != "" && s.undo == key && time.Since(s.undoAt) < hostUndoAsks
}
