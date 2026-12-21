package tui

import (
	"context"
	"strings"
)

const consoleViewNote = "View: Console. /view board or /view classic leaves Console."

// /view runs on the priority command lane. Only the terminal loop may
// replace the attachment, including its painted decision and editor.
func (w *Workspace) selectTerminalView(ctx context.Context, view string) (string, error) {
	actor, _ := ctx.Value(settingsActorKey{}).(string)
	if view == "console" && (sourceOfContext(ctx) != commandSourceBoard || w.uiEvents == nil && w.screen == nil) {
		return "Choose /view console in the terminal.", nil
	}
	if !w.postUI(ctx, func() {
		if view != "console" {
			w.detachConsole()
			return
		}
		if c := w.palette.consoleStatus; c != nil && c.actor == actor {
			return
		}
		w.detachConsole()
		c := newConsoleStatus(actor)
		c.focus = &consoleFocus{}
		c.firstUse = w.newConsoleFirstUse()
		// The adapter saves as owner. Never give it an input path for
		// an anonymous attachment or a different actor.
		if actor == "owner" {
			c.panels = w.newConsolePanels(c.capturePanels)
		}
		w.typing.settle = nil
		w.palette.consoleStatus = c
	}) {
		return "", ctx.Err()
	}
	reply := w.setBoardView(view == "classic")
	if view == "console" {
		return consoleViewNote, nil
	}
	return reply, nil
}

func (w *Workspace) detachConsole() {
	w.mountConsole(nil)
	if w.palette == nil || w.palette.consoleStatus == nil {
		return
	}
	c := w.palette.consoleStatus
	c.closePanels()
	if w.palette.IsOpen() {
		w.palette.Close()
	}
	w.palette.consoleStatus = nil
	w.typing.settle = nil
	if c.focus != nil {
		w.closeCompletion()
		w.composer.SetText("")
		w.composer.pastes = nil
		w.composer.historyIndex, w.composer.savedBuffer = -1, nil
		w.composer.searchMode = false
		w.composer.searchQuery, w.composer.searchMatches = nil, nil
		w.say.open.Store(false)
	}
	*c = consoleStatus{}
}

// Park the draft while Board keys own the keyboard. Keep paste payloads
// with their placeholders, separate from any command typed from KEYS.
type consoleFocus struct {
	keys         bool
	text         string
	cursor       int
	pastes       []string
	historyIndex int
	savedBuffer  []rune
}

func (w *Workspace) consoleType(c *consoleStatus) {
	c.closePanels()
	f := c.focus
	w.composer.SetText(f.text)
	w.composer.SetCursor(f.cursor)
	w.composer.pastes = f.pastes
	w.composer.historyIndex, w.composer.savedBuffer = f.historyIndex, f.savedBuffer
	*f = consoleFocus{}
	c.keys = false
	c.blurAttention()
}

func (w *Workspace) consoleFocusKey(event KeyEvent) bool {
	c := w.homeConsoleStatus()
	if c == nil || c.focus == nil || !w.consoleInputFree() {
		return false
	}
	if w.composer.IsSearchMode() {
		if event.Type == KeyEsc {
			w.composer.HandleKey(event)
			return true
		}
		return event.Type == KeyTab
	}
	if c.editor.Open {
		return event.Type == KeyTab
	}
	if c.focus.keys && w.composing() || strings.HasPrefix(w.composer.Text(), "/") {
		// A slash command or an editor opened from KEYS owns its own
		// cancellation and completion.
		return false
	}
	// Ctrl+K still belongs to the line editor whenever it has input.
	palette := event.Type == KeyCtrlK && !c.keys && !w.composing()
	if palette || event.Type == KeyTab || event.Type == KeyEsc && !c.keys {
		w.typing.settle = nil
		w.mu.RLock()
		w.boardUI.ack, w.boardUI.ackSeq = w.state.LastOutput, w.outputSeq.Load()
		w.mu.RUnlock()
		if c.keys {
			w.consoleType(c)
		} else {
			c.focus.text, c.focus.cursor, c.focus.pastes = w.composer.Text(), w.composer.CursorPos(), w.composer.pastes
			c.focus.historyIndex, c.focus.savedBuffer = w.composer.historyIndex, w.composer.savedBuffer
			w.composer.historyIndex, w.composer.savedBuffer = -1, nil
			w.composer.SetText("")
			w.composer.pastes = nil
			w.say.open.Store(false)
			c.focus.keys, c.keys = true, true
		}
		return !palette
	}
	return false
}

// Give the first character to the existing editor before the bare Board
// typing guard. Leave an empty prompt free for global chords and overlays.
func (w *Workspace) beginConsoleInput(event KeyEvent) {
	c := w.homeConsoleStatus()
	if c == nil || c.focus == nil || c.focus.keys || event.settled || !w.consoleAttentionFree() {
		return
	}
	if event.Type == KeyPaste || event.Type == KeyEnter || event.Type == KeyRune && event.Rune != '/' {
		w.openSay()
	}
}
