package tui

import (
	"context"
)

func (w *Workspace) handleBoardInboxKey(ctx context.Context, event KeyEvent) bool {
	if !w.boardInboxAvailable() {
		return false
	}
	w.inboxView.Update(w.boardInbox())
	if w.inboxView.Confirming() {
		switch event.Type {
		case KeyEsc:
			w.inboxView.Cancel()
		case KeyBackspace:
			w.inboxView.Backspace()
			if w.inboxView.WantsText() && w.inboxView.RequiresDeliberateEnter() {
				w.boardUI.inboxArm = w.armKey(event)
			}
		case KeyPaste:
			if w.inboxView.WantsText() {
				w.inboxView.Input(event.Paste)
			} else {
				w.inboxView.Cancel()
			}
		case KeyRune:
			if !w.inboxView.WantsText() {
				// x cancels a confirmation that reads no text, as the help
				// says; any other letter there is typing and cancels it
				// too, so a typed sentence never decides. In a typed id or
				// reason it is just a letter.
				w.inboxView.Cancel()
				if event.Rune != 'x' {
					w.setOutput("Not decided: a letter cancels the question. Press the decision's key, then Enter a moment later.", false)
				}
				break
			}
			w.inboxView.Input(string(event.Rune))
		case KeyEnter:
			if w.inboxView.RequiresDeliberateEnter() && !w.deliberateConfirm(w.boardUI.inboxArm, event) {
				// A decision that reads no text takes only a deliberate
				// Enter: the next key, a moment after a or d.
				if w.inboxView.WantsText() {
					w.boardUI.inboxArm = w.armKey(event)
					break
				}
				w.inboxView.Cancel()
				w.setOutput("Not decided: that Enter came right after the key. Press the decision's key, then Enter a moment later.", true)
				break
			}
			item, _ := w.inboxView.Current()
			if d, ok := w.inboxView.Confirm(); ok {
				if err := w.decideInbox(ctx, d); err != nil {
					if !w.sayStillInHost(err) {
						w.setOutput("Permission decision failed: "+err.Error(), true)
					}
				} else if item.ReassignTaskID() != "" && w.boardUI.decisionFocus == focusDecision {
					w.closeDecisionFocus()
				}
			}
		default:
			return false
		}
		return true
	}
	if w.composing() {
		return false
	}
	switch event.Type {
	case KeyUp:
		w.inboxView.Move(-1)
	case KeyDown:
		w.inboxView.Move(1)
	case KeyEnter:
		w.inboxView.Begin('i')
	case KeyEsc:
		w.inboxView.Cancel()
	case KeyRune:
		switch event.Rune {
		case 'j':
			w.inboxView.Move(1)
		case 'k':
			w.inboxView.Move(-1)
		case 'a', 'A', 'd', 'i', 'r', 'x':
			w.inboxView.Begin(event.Rune)
			w.boardUI.inboxArm = w.armKey(event)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (w *Workspace) boardInboxAvailable() bool {
	return !(!w.boardVisible() || w.hostView.Load() || w.memView.Load() || w.provView.Load() || w.verView.Load() || w.secView.Load() || w.planView.Load() || w.archView.Load() || len(w.boardInbox()) == 0 || w.diffViewer.IsOpen() || w.palette.IsOpen())
}
