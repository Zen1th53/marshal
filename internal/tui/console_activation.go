package tui

import (
	"context"
	"strings"
)

const consoleViewNote = "View: Console. /view board or /view classic leaves Console."

func consoleActor(ctx context.Context) string {
	// The person at this terminal is the owner here exactly as for
	// /marshal settings. A command nobody typed gets no authority.
	actor, explicit := settingsActor(ctx)
	if !explicit && isAutomaticProposalContext(ctx) {
		actor = ""
	}
	return actor
}

// /view runs on the priority command lane. Only the terminal loop may
// replace the attachment, including its painted decision and editor.
func (w *Workspace) selectTerminalView(ctx context.Context, view string) (string, error) {
	if view == "console" && (sourceOfContext(ctx) != commandSourceBoard || w.uiEvents == nil && w.screen == nil) {
		return "Choose /view console in the terminal.", nil
	}
	actor := consoleActor(ctx)
	if !w.postUI(ctx, func() {
		if view != "console" {
			// The Console's line is the chat's own input. The Board that takes
			// the Console's place has the keys, as its title and keys say.
			left := w.palette != nil && w.palette.consoleStatus != nil
			w.detachConsole()
			if left && view == "board" {
				w.focusNativeChat(false)
			}
			return
		}
		w.attachConsole(actor)
	}) {
		return "", ctx.Err()
	}
	reply := w.setBoardView(view == "classic")
	if view == "console" {
		return consoleViewNote, nil
	}
	return reply, nil
}

// Open Console once before the first paint. Keep a preselected attachment
// and leave classic terminals alone, even when resuming an active run.
func (w *Workspace) openDefaultConsole(ctx context.Context) {
	if !w.homeBoardOn() || !w.boardVisible() || sourceOfContext(ctx) != commandSourceBoard {
		return
	}
	if w.palette.consoleStatus == nil {
		w.attachConsole(consoleActor(ctx))
	}
}

func (w *Workspace) attachConsole(actor string) {
	if c := w.palette.consoleStatus; c != nil && c.actor == actor {
		return
	}
	w.detachConsole()
	c := newConsoleStatus(actor)
	c.focus = &consoleFocus{}
	c.thread = w.newConsoleThread()
	c.firstUse = w.newConsoleFirstUse()
	// Only the owner changes the preference. Never give it an input path for
	// an anonymous attachment or a different actor.
	if actor == "owner" {
		c.panels = w.newConsolePanels(actor, c.capturePanels)
	}
	w.typing.settle = nil
	w.palette.consoleStatus = c
}

func (w *Workspace) detachConsole() {
	w.mountConsole(nil)
	if w.palette == nil || w.palette.consoleStatus == nil {
		return
	}
	c := w.palette.consoleStatus
	if c.thread != nil {
		c.thread.dispose()
	}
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
	chat         *consoleThreadLog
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

func (w *Workspace) consoleFocusKey(ctx context.Context, event KeyEvent) bool {
	if w.consoleDeliveryKey(event) {
		return true
	}
	c := w.homeConsoleStatus()
	if event.Type == KeyTab && c != nil && c.focus != nil && w.openingAnimating() && !w.answerWaitsForOwner() {
		w.endOpening()
	}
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
	// TYPE is the Board's editor when the chat has not been entered, as after a
	// reopened window. Esc stops the running answer from here too.
	if event.Type == KeyEsc && !c.focus.keys && w.nativeChatShown() && w.stopTurnKey(ctx, w.composerChat()) {
		return true
	}
	// Ctrl+K still belongs to the line editor whenever it has input.
	palette := event.Type == KeyCtrlK && !c.keys && !w.composing()
	if palette || event.Type == KeyTab || event.Type == KeyEsc && !c.keys {
		w.typing.settle = nil
		w.mu.RLock()
		w.boardUI.ack, w.boardUI.ackSeq = w.state.LastOutput, w.outputSeq.Load()
		w.mu.RUnlock()
		if c.keys {
			chat := c.focus.chat
			w.consoleType(c)
			if chat != nil && chat == w.consoleThreadCurrent() && !w.composing() {
				w.focusNativeChat(true)
			}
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

// beginConsoleInput gives the first character of an empty line to its editor
// before the bare Board typing guard. An empty prompt stays free for global
// chords and overlays. With a conversation open the text belongs to the chat's
// own input, which has the lists for @ and ?; without one, ? shows the keys.
// It reports whether the key was used here.
func (w *Workspace) beginConsoleInput(ctx context.Context, event KeyEvent) bool {
	c := w.homeConsoleStatus()
	if c == nil || c.focus == nil || c.focus.keys || event.settled {
		return false
	}
	// The first letter of a message closes an open answer and is still typed.
	// The answer keeps its own keys.
	if !w.composing() && (event.Type == KeyPaste || event.Type == KeyRune && !strings.ContainsRune("/jkcD", event.Rune)) {
		w.closeBoardAnswer()
	}
	// What is typed while the opening plays ends it and is not lost.
	if (event.Type == KeyPaste || event.Type == KeyRune) && w.openingAnimating() && !w.answerWaitsForOwner() {
		w.endOpening()
	}
	text := event.Type == KeyPaste || event.Type == KeyRune && event.Rune != '/'
	if text && w.composer.Text() == "" && !w.composer.IsSearchMode() && w.consoleInputFree() &&
		w.nativeChatShown() && w.homeThread() != nil {
		if event.Type == KeyRune && w.say.open.Load() && w.typing.wordAfterS(event) {
			// The s that opened the box was the first letter of this word.
			w.chat.mu.Lock()
			w.chat.view.Insert("s")
			w.chat.mu.Unlock()
		}
		w.say.open.Store(false)
		w.focusNativeChat(true)
		return w.handleDockedChatKey(ctx, event)
	}
	if !w.consoleAttentionFree() {
		return false
	}
	if isRune(event, '?') && !event.Burst {
		w.openBoardHelp()
		return true
	}
	if text || event.Type == KeyEnter {
		w.openSay()
	}
	return false
}

// Only replace the split on Console Home when the conversation has a history to
// show. Any other chat keeps its own view, input and scroll position.
func (w *Workspace) homeThread() *consoleThread {
	c := w.mountedConsole()
	if c == nil || c.thread == nil || !w.onBoardHome() || w.pickerOpen() ||
		w.launchBlocked() || w.openingAnimating() || w.consoleThreadCurrent() == nil {
		return nil
	}
	return c.thread
}

// enterConversationBox gives the open conversation's own editor the keyboard
// and the draft when TYPE is in the Board's editor, as after a command. The
// provider's functions belong to that editor. It does nothing while a command,
// a paste, a search or anything over the Console has the keys.
func (w *Workspace) enterConversationBox() {
	c := w.homeConsoleStatus()
	if c == nil || c != w.consoleMount || c.focus == nil || c.focus.keys || c.editor.Open ||
		c.delivery.open || c.delivery.editor != nil || !w.consoleInputFree() || w.homeThread() == nil ||
		w.composer.IsSearchMode() || len(w.composer.pastes) != 0 || strings.HasPrefix(w.composer.Text(), "/") {
		return
	}
	text, caret := w.composer.Text(), w.composer.CursorPos()
	w.composer.SetText("")
	w.say.open.Store(false)
	if text != "" {
		w.chat.mu.Lock()
		if parked := w.chat.view.Text(); parked != "" {
			// Both editors held a draft: nothing of either is lost.
			text, caret = parked+" "+text, len([]rune(parked))+1+caret
		}
		w.chat.view.SetDraft(text, caret)
		w.chat.mu.Unlock()
	}
	w.focusNativeChat(true)
}

func (w *Workspace) handleDockedChatKey(ctx context.Context, event KeyEvent) bool {
	switch event.Type {
	case KeyAltM, KeyAltP, KeyShiftTab:
		w.enterConversationBox()
	}
	if (event.Type == KeyAltM || event.Type == KeyAltP) && !(w.nativeChatShown() && w.nativeChatFocused()) {
		// Outside the chat's input this is Esc and a letter typed at once.
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyEsc, Raw: event.Raw[:1], At: event.At})
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: rune(event.Raw[1]), Raw: event.Raw[1:], At: event.At})
		return true
	}
	// An open list of actions reads what is typed; none of it is a message.
	if w.palette != nil && w.palette.IsOpen() {
		return false
	}
	if w.palette == nil || w.palette.consoleStatus == nil || !w.nativeChatFocused() || w.consoleThreadCurrent() == nil {
		return w.handleNativeChatKey(ctx, event)
	}
	// Let the normal handlers decide confirmations and modal input before
	// a focused chat can consume printable keys or scroll behind a popup.
	if w.stopAsk.Load() || w.keyQuestionOpen() || w.interruptArmed ||
		w.palette.IsOpen() || w.boardHelp.Load() || w.diffViewer.IsOpen() ||
		w.completionOpen || w.marshalPickerOpen() || w.pickerOpen() ||
		w.inboxView.Inspecting() || w.boardConfirmArmed() {
		return false
	}
	thread := w.homeThread()
	if thread == nil {
		return w.handleNativeChatKey(ctx, event)
	}
	// The native controller already closes an answer on F11 without
	// leaving the chat. Give the popup its scrolling and dismissal keys.
	if event.Type != KeyF11 && w.boardAnswerText() != "" && w.handleBoardAnswerKey(event) {
		return true
	}
	switch event.Type {
	case KeyUp, KeyDown, KeyPgUp, KeyPgDn, KeyTab:
		// The other keys come to the menus through the chat's own handler.
		if w.composerKey(ctx, event) {
			return true
		}
	}
	if event.Type == KeyTab {
		// Park the native draft in its own editor. Tab back only restores
		// focus if this is still the same conversation.
		c := w.palette.consoleStatus
		w.focusNativeChat(false)
		if c.focus.keys || w.consoleFocusKey(ctx, event) {
			c.focus.chat = w.consoleThreadCurrent()
		}
		return true
	}
	return thread.key(ctx, event)
}
