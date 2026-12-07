package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// CheckWorkspaceLaunch keeps the terminal cancellable while the launcher's
// metadata check is running. Quick checks finish before a Board is needed.
func CheckWorkspaceLaunch(ctx context.Context, in io.Reader, out io.Writer, check func(context.Context) error) (bool, error) {
	terminal := NewTerminal(in, out)
	if !terminal.IsTerminal() {
		return true, check(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- check(ctx) }()
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-result:
		return true, err
	case <-ctx.Done():
		return false, <-result
	case <-timer.C:
	}
	if err := terminal.MakeRaw(); err != nil {
		return false, err
	}
	defer terminal.Restore()
	terminal.EnterAltScreen()
	defer terminal.LeaveAltScreen()
	fmt.Fprint(out, "Marshal Board\r\n\r\n  Checking this folder…   [q] Quit\r\n")
	keys := make(chan error, 1)
	go func() {
		for {
			key, err := terminal.ReadKeyContext(ctx)
			if err != nil || workspaceWarningQuit(key) {
				keys <- err
				return
			}
		}
	}()
	select {
	case err := <-result:
		cancel()
		<-keys
		return true, err
	case err := <-keys:
		cancel()
		<-result
		if errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
			err = nil
		}
		return false, err
	}
}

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
