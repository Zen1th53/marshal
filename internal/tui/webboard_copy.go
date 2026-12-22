package tui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/browser"
)

// /marshal web copy puts a fresh one-use Web Board link on the clipboard,
// for a browser other than the one the Board opens (on macOS through
// pbcopy, elsewhere through the terminal's OSC 52). The link never goes to
// the footer or Activity on success.

// webLinkCopy is the seam the copy writes through; nil is copyToClipboard.
// It reports whether the clipboard surely holds the text (pbcopy) or the
// text was only sent to the terminal (OSC 52, which has no reply).
var webLinkCopy func(w *Workspace, text string) (sure bool, err error)

// webLinkNote is browser.LinkNote; tests replace it.
var webLinkNote = browser.LinkNote

// linkNote is what an owner who asks for a link should know about opening it
// from here, on a line of its own, or "".
func linkNote(link string) string {
	if headlessDisplay() {
		return ""
	}
	if note := webLinkNote(context.Background(), link); note != "" {
		return "\n" + note
	}
	return ""
}

func (w *Workspace) marshalWebCopy() (string, error) {
	url, err := w.webBoardLink()
	if err != nil {
		return "", err
	}
	// After a restart the gates are read in the background: read them now so
	// a pending Accept is not missed by a link copied right away.
	w.gates.mu.Lock()
	known := w.gates.contract != nil
	w.gates.mu.Unlock()
	if !known && w.runtime != nil {
		refresh, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		w.refreshGates(refresh)
		cancel()
	}
	if w.architectureAcceptPending() {
		// While the Board asks for the Accept, the link opens Architecture.
		url += "#architecture"
	}
	note := linkNote(url)
	sure, err := w.copyBoardLink(url)
	if err != nil {
		return w.webLinkReply(url, "Could not reach the clipboard."+note), nil
	}
	if !sure {
		return w.webLinkReply(url, "Sent a new Web Board link to your terminal's clipboard. If paste finds nothing, select the link above (in tmux, set-clipboard must be on)."+note), nil
	}
	return "Copied a new Web Board link to the clipboard. Paste it in a browser on this computer; it works once and can act for you, so keep it private." + note, nil
}

func (w *Workspace) copyBoardLink(link string) (bool, error) {
	if webLinkCopy != nil {
		return webLinkCopy(w, link)
	}
	return copyToClipboard(w, link)
}

// copyToClipboard writes text with pbcopy on macOS, and as OSC 52 to the
// terminal elsewhere.
func copyToClipboard(w *Workspace, text string) (bool, error) {
	if runtime.GOOS == "darwin" && !remoteBoardSession() {
		if path, err := exec.LookPath("pbcopy"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, path)
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err == nil {
				return true, nil
			}
		}
	}
	if w.terminal == nil || w.terminal.out == nil || !w.terminal.IsTerminal() {
		return false, errors.New("no clipboard")
	}
	if _, err := fmt.Fprintf(w.terminal.out, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(text))); err != nil {
		return false, err
	}
	return false, nil
}
