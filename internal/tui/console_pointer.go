package tui

import (
	"context"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// Use the last painted row, including its scroll offset. Motion only moves
// the highlight. A press uses the same selection and validation as a key.
func (w *Workspace) consolePointer(ctx context.Context, event KeyEvent, hover bool) bool {
	if !w.boardVisible() || w.diffViewer.IsOpen() {
		return false
	}
	h, ok := w.boardHits.at(event.MouseRow-1, event.MouseColumn-1)
	if c := w.mountedConsole(); !ok && (c == nil || !c.editor.Open) {
		return false
	}
	if w.palette.IsOpen() {
		if hover && h.kind == hitPaletteRow && (w.mountedConsole() != nil || w.palette.list != nil) {
			i, err := strconv.Atoi(h.id)
			if err == nil && i >= 0 && i < len(w.palette.filtered) && i != w.palette.Selected() {
				w.palette.hovering = true
				w.palette.Select(i)
				return true
			}
		}
		return false
	}
	if w.completionOpen {
		if h.kind != hitCompletionRow || h.index >= len(w.completions) || w.completions[h.index] != h.id {
			return false
		}
		if hover && w.completionIndex == h.index {
			return false
		}
		w.completionIndex = h.index
		if !hover && w.takeLineAction(ctx) {
			return true
		}
		if !hover {
			w.acceptCompletion()
			if strings.HasPrefix(h.id, "/") && strings.TrimSpace(w.composer.Text()) == h.id {
				w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter})
			}
		}
		return true
	}
	if w.marshalPickerOpen() {
		if hover && h.kind == hitPicker && h.action == 0 {
			p := &w.marshalPicker
			p.mu.Lock()
			defer p.mu.Unlock()
			for i, c := range p.cfg.cands {
				if c.provider == h.id && p.cursor != i {
					p.cursor = i
					return true
				}
			}
		}
		return false
	}
	c := w.mountedConsole()
	if c == nil || c.focus == nil || w.inboxView.Confirming() || w.boardHelp.Load() || w.consoleAsking() {
		return false
	}
	if c.editor.Open {
		// A click beside the editor closes it, as beside any other list.
		if hover {
			return false
		}
		c.handleKey(KeyEvent{Type: KeyEsc})
		return true
	}
	switch h.kind {
	case hitComposerRow:
		s := &w.chatLine
		s.mu.Lock()
		if s.pending || rune(s.menu) != h.action || h.index >= len(s.rows) || s.rows[h.index].text != h.id {
			s.mu.Unlock()
			return false
		}
		if hover && s.selected == h.index {
			s.mu.Unlock()
			return false
		}
		menu := s.menu
		s.selected = h.index
		act := s.rows[h.index].act != ""
		insert := s.rows[h.index].insert
		s.mu.Unlock()
		if !hover {
			if act {
				w.takeSlashAction(ctx)
			} else if menu.picker() {
				w.pick(ctx, w.composerChat())
			} else if w.acceptRow(false) && menu == menuCommands {
				// A click chooses only this command. Never submit arguments
				// or other draft text the owner was still editing.
				draft, _, _ := w.composerDraft()
				if strings.TrimSpace(draft) == insert && strings.HasPrefix(insert, "/") {
					w.handleDockedChatKey(ctx, KeyEvent{Type: KeyEnter})
				}
			}
		}
		return true
	case hitConsoleStatus:
		if hover || c.actor != "owner" || !w.consoleShownFree() {
			return false
		}
		switch h.id {
		case "focus", "keys":
			if h.id == "keys" && c.keys {
				w.openBoardHelp()
			} else if c.keys {
				w.consoleFocusKey(ctx, KeyEvent{Type: KeyTab})
			} else {
				w.consoleTakeKeys(ctx, c)
			}
		case "first":
			w.handleWorkModeKey(KeyEvent{Type: KeyRune, Rune: h.action})
		case "mode":
			w.openSettingValues(ctx, settingscatalog.Row{Key: "work-mode", Effective: w.boardV2().Top.WorkMode, Applies: "next goal"}, "Work mode")
		case "engine":
			w.openMarshalPicker(ctx)
		case "Actions":
			w.palette.Open()
		case "Web":
			w.openWebBoardKey()
		case "Conversations":
			w.runCommand(ctx, "/sessions")
		case "advanced":
			w.openConsolePanel(ctx, c, 'A')
		case "waits":
			if c.panels != nil && c.panels.Open() {
				c.closePanels() // the card was behind it
			} else {
				c.attention.dock.Page(c.attention.drawn.Revision, true)
			}
		case "task", "turn":
			w.openConsolePanel(ctx, c, 'r')
		case "limits", "resets", "plan", "host":
			w.openConsolePanel(ctx, c, 'l')
		default:
			w.setOutput("There is nothing to open here. Actions, More, Edit the status line changes this line.", false)
		}
		return true
	}
	return false
}

// openConsolePanel opens or closes a page of the Console, as its key does.
func (w *Workspace) openConsolePanel(ctx context.Context, c *consoleStatus, key rune) {
	if c.panels == nil {
		return
	}
	if key != 'A' && !c.panelsBeside() {
		w.setOutput(panelWaits, false)
		return
	}
	w.consoleTakeKeys(ctx, c)
	_, c.panelHint = c.panels.Key(ctx, true, KeyEvent{Type: KeyRune, Rune: key})
}

// statusPanelSpots records the rows of the open status editor, painted with its
// first cell at row, col.
func (c *consoleStatus) statusPanelSpots(v boardVisual, spots []console.StatusSpot, row, col int) {
	w := c.attention.w
	if w == nil || c.actor == "" {
		return
	}
	for _, s := range spots {
		v.hit(boardHit{kind: hitKey, row: row + s.Row, x0: col + s.From, x1: col + s.To, id: "status:" + s.Key, free: true,
			to: func(context.Context, KeyEvent) {
				if c != w.mountedConsole() || !c.editor.Open || !c.keys {
					return
				}
				if s.Item >= 0 {
					c.editor.Selected = s.Item
				}
				event := KeyEvent{Type: KeyRune, Rune: []rune(s.Key)[0]}
				if s.Key == console.StatusClose {
					event = KeyEvent{Type: KeyEsc}
				}
				c.handleKey(event)
			}})
	}
}
