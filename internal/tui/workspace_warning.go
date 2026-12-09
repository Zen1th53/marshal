package tui

import (
	"context"
	"errors"
	"fmt"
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
	width, _ := terminal.Size()
	fmt.Fprint(out, "Marshal Board\r\n\r\n")
	for _, line := range wrap(warning, max(1, width-4)) {
		fmt.Fprintf(out, "  %s\r\n", line)
	}
	if canConfirm {
		fmt.Fprint(out, "\r\n[y] Use this folder   [q] Quit\r\n")
	} else {
		fmt.Fprint(out, "\r\n[q] Quit\r\n")
	}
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

func (w *Workspace) SetWorkspaceNotice(notice string) {
	w.workspaceNotice = notice
}
