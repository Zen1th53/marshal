package tui

import (
	"context"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Use the last painted row, including its scroll offset. Motion only moves
// the highlight. A press uses the same selection and validation as a key.
func (w *Workspace) consolePointer(ctx context.Context, event KeyEvent, hover bool) bool {
	if !w.boardVisible() || w.diffViewer.IsOpen() {
		return false
	}
	h, ok := w.boardHits.at(event.MouseRow-1, event.MouseColumn-1)
	if !ok {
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
	if c == nil || c.focus == nil || w.inboxView.Confirming() || w.boardHelp.Load() || w.consoleAsking() || c.editor.Open {
		return false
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
		insert := s.rows[h.index].insert
		s.mu.Unlock()
		if !hover {
			if menu.picker() {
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
		case "Functions":
			w.palette.Open()
		case "Conversations":
			w.runCommand(ctx, "/sessions")
		default:
			w.consoleTakeKeys(ctx, c)
			c.handleKey(KeyEvent{Type: KeyRune, Rune: 'S'})
		}
		return true
	}
	return false
}
