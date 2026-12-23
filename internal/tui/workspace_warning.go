package tui

import (
	"context"
	"errors"
	"io"
)

func workspaceWarningQuit(key KeyEvent) bool {
	return key.Type == KeyEsc || key.Type == KeyCtrlC || key.Type == KeyRune && key.Rune == 'q'
}

// ShowWorkspaceLaunchWarning is the Board before there is a project to open.
// It uses the caller's terminal and needs no runtime, provider or project state.
func ShowWorkspaceLaunchWarning(ctx context.Context, in io.Reader, out io.Writer, warning string, canConfirm bool) (bool, error) {
	terminal := NewTerminal(in, out)
	if !terminal.IsTerminal() {
		return false, nil
	}
	if err := terminal.MakeRaw(); err != nil {
		return false, err
	}
	defer terminal.Restore()
	terminal.EnterAltScreen()
	defer terminal.LeaveAltScreen()
	width, height := terminal.Size()
	lines := []string{"Marshal Board", ""}
	for _, line := range wrap(warning, max(1, width-4)) {
		lines = append(lines, "  "+line)
	}
	if canConfirm {
		lines = append(lines, "", "[y] Use this folder   [q] Quit", "")
	} else {
		lines = append(lines, "", "[q] Quit", "")
	}
	NewScreen(terminal).Render(lines, width, height, min(len(lines), height), 1)
	for {
		key, err := terminal.ReadKeyContext(ctx)
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, context.Canceled):
			return false, nil
		case err != nil:
			return false, err
		case workspaceWarningQuit(key):
			return false, nil
		case canConfirm && key.Type == KeyRune && key.Rune == 'y':
			return true, nil
		}
	}
}

// SetWorkspaceNotice shows what the start of this window has to tell. The
// Console keeps it above the prompt until the owner does something, and
// Activity keeps it after that.
func (w *Workspace) SetWorkspaceNotice(notice string) {
	w.workspaceNotice = notice
	if notice != "" {
		w.memoryAnswer(notice, false)
		w.RecordActivity(notice)
	}
}
