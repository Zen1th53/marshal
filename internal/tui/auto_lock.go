package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// lockSign stands before what cannot be chosen yet. Common terminal fonts
// have it and it is one cell wide; the ASCII theme draws an x.
const lockSign = "⊘"

const lockedAutoLabel = lockSign + " Auto · Soon"

// workModeKeys is the first question of a new project.
func workModeKeys() string {
	if marshal.AutoLocked() {
		return "[m/M] Manual · " + lockedAutoLabel + " — Manual waits for you at each stage."
	}
	return "[a/A] Auto · [m/M] Manual — Auto runs every stage. Manual waits for you at each stage."
}

// chooseModeFirst answers a key that needs the work mode to be chosen.
func chooseModeFirst(ask string) string {
	if marshal.AutoLocked() {
		return ask + ": m/M for Manual. Auto is locked and comes back soon."
	}
	return ask + ": a/A for Auto or m/M for Manual."
}

func workModeFirstReason(*Workspace) string { return chooseModeFirst("Choose a work mode first") }

// refuseLockedAuto answers the choice of Auto in place while it is locked and
// changes nothing.
func (w *Workspace) refuseLockedAuto(mode string) bool {
	if mode != string(marshal.WorkModeAuto) || !marshal.AutoLocked() {
		return false
	}
	w.setOutput(marshal.AutoLockedText, false)
	w.requestRepaint()
	return true
}

// sayAutoLocked tells the owner once that a project of an earlier version was
// moved from Auto to Manual, and where unfinished work is.
func (w *Workspace) sayAutoLocked(ctx context.Context) {
	reader := "board"
	if w.attachedWindow() {
		// The host shows its line in Activity; this window answers its owner.
		reader = "window"
	}
	note := w.runtime.TakeAutoLockNotice(ctx, reader)
	if note == "" {
		return
	}
	w.RecordActivity(note)
	w.setOutput(note, false)
	w.requestRepaint()
}

// keepAutoLockNotice has the Web Board show the same notice until a page says
// that it did.
func (w *Workspace) keepAutoLockNotice(ctx context.Context) {
	id, text := w.runtime.WaitingAutoLockNotice(ctx)
	w.launch.mu.Lock()
	w.launch.notice = vm.Notice{ID: id, Text: text}
	w.launch.mu.Unlock()
}

// webNoticeShown ends the notice id for the Web Board. One that is not waiting
// is ended already.
func (w *Workspace) webNoticeShown(ctx context.Context, id string) error {
	w.launch.mu.Lock()
	defer w.launch.mu.Unlock()
	if w.launch.notice.ID != id {
		return nil
	}
	if err := w.runtime.AutoLockNoticeShown(ctx, id); err != nil {
		return err
	}
	w.launch.notice = vm.Notice{}
	return nil
}
