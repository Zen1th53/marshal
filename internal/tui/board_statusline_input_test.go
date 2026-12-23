//go:build linux

package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// splitWorkspace has a running chat beside the Board.
func splitWorkspace(t *testing.T) *Workspace {
	t.Helper()
	w := quitTestWorkspace(t)
	t.Cleanup(w.Close)
	w.workDir = t.TempDir()
	withDrawnChat(t, w)
	return w
}

// splitFrameOf paints a frame and returns it with where its parts are.
func splitFrameOf(t *testing.T, w *Workspace, cols, rows int) ([]string, *splitFrame) {
	t.Helper()
	lines, _, _ := w.frameLines(cols, rows)
	split := w.dock.split.Load()
	if split == nil {
		t.Fatalf("no chat beside the Board at %dx%d", cols, rows)
	}
	for i := range lines {
		lines[i] = StripANSI(lines[i])
	}
	return lines, split
}

func scrolledChat(w *Workspace) int {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.view.Scrolled()
}

// TestPasteOverTheLimit: of a paste over 4 MiB the first part is taken, whole
// characters only, the owner is told, and the next key is a key again.
func TestPasteOverTheLimit(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       int // bytes kept
		cut        bool
	}{
		{"exactly the limit", strings.Repeat("a", pasteMax), pasteMax, false},
		{"over the limit", strings.Repeat("a", pasteMax+100_000), pasteMax, true},
		{"limit inside a character", "a" + strings.Repeat("é", pasteMax/2+50_000), pasteMax - 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, wr, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			wrote := make(chan error, 1)
			go func() {
				_, err := wr.WriteString(pasteStart + tc.text + pasteEnd + "x")
				wrote <- err
			}()
			// Closing the reader also ends a writer that is still waiting.
			defer func() { r.Close(); <-wrote; wr.Close() }()
			term := NewTerminal(r, nil)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			event, err := term.ReadKeyContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if event.Type != KeyPaste || event.PasteCut != tc.cut || len(event.Paste) != tc.want ||
				!utf8.ValidString(event.Paste) || !strings.HasPrefix(tc.text, event.Paste) {
				t.Fatalf("type %v, cut %t, %d bytes; want a paste, cut %t, %d bytes", event.Type, event.PasteCut, len(event.Paste), tc.cut, tc.want)
			}
			if next, err := term.ReadKeyContext(ctx); err != nil || next.Type != KeyRune || next.Rune != 'x' {
				t.Fatalf("key after the paste: %v %q, %v", next.Type, next.Rune, err)
			}

			w := splitWorkspace(t)
			w.focusNativeChat(true)
			if w.handleTerminalKey(t.Context(), event) {
				t.Fatal("the paste closed the window")
			}
			w.chat.mu.Lock()
			draft, entries := w.chat.view.Text(), w.chat.view.Entries()
			w.chat.mu.Unlock()
			if draft != event.Paste {
				t.Fatalf("the chat's input holds %d bytes of %d", len(draft), len(event.Paste))
			}
			note := fmt.Sprintf("only its first %d characters are here", utf8.RuneCountInString(event.Paste))
			told := false
			for _, e := range entries {
				told = told || e.Role == chat.Note && strings.Contains(e.Text, note)
			}
			if told != tc.cut {
				t.Fatalf("told about a cut paste = %t, want %t", told, tc.cut)
			}
		})
	}
}

// TestWheelScrollsTheChatUnderIt: the wheel moves the chat it is over, also
// while the Board has the keyboard, and leaves the keyboard where it is.
func TestWheelScrollsTheChatUnderIt(t *testing.T) {
	for _, focused := range []bool{false, true} {
		t.Run(fmt.Sprintf("chat has the keyboard %t", focused), func(t *testing.T) {
			w := splitWorkspace(t)
			w.chat.mu.Lock()
			for i := range 80 {
				w.chat.view.Append(chat.Entry{Role: chat.Note, Text: fmt.Sprintf("line %d", i)})
			}
			w.chat.mu.Unlock()
			w.focusNativeChat(focused)
			wheel := func(button, row, col int) {
				t.Helper()
				w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseButton: button, MouseRow: row, MouseColumn: col})
				if w.nativeChatFocused() != focused {
					t.Fatal("the wheel moved the keyboard")
				}
			}
			_, split := splitFrameOf(t, w, 140, 40)
			chatW, top := split.chatW, split.top
			for _, step := range []struct {
				name             string
				button, row, col int
				want             int
				unfocused        bool // a chat with the keyboard takes the wheel anywhere
			}{
				{"up over the chat", 64, 10, 10, 3, false},
				{"up on its last column", 64, 10, chatW, 6, false},
				{"down over the chat", 65, 10, 10, 3, false},
				{"up over the Board", 64, 10, chatW + 2, 3, true},
				{"up over the titles", 64, top, 10, 3, true},
				{"down to the end", 65, top + 1, 1, 0, false},
				{"down past the end", 65, 10, 10, 0, false},
			} {
				if step.unfocused && focused {
					continue
				}
				splitFrameOf(t, w, 140, 40)
				wheel(step.button, step.row, step.col)
				if got := scrolledChat(w); got != step.want {
					t.Fatalf("%s: scrolled %d lines, want %d", step.name, got, step.want)
				}
			}
			splitFrameOf(t, w, 140, 40)
			wheel(64, 10, 10)
			lines, _ := splitFrameOf(t, w, 140, 40)
			if text := strings.Join(lines, "\n"); !strings.Contains(text, "3 newer lines") || strings.Contains(text, "line 79") {
				t.Fatalf("the frame did not follow the wheel:\n%s", text)
			}
		})
	}
}

// TestClickOnMOpensTheMarshalPicker: every cell of [m] in the chat's title
// opens the picker; the cells beside it only move the keyboard to the chat.
func TestClickOnMOpensTheMarshalPicker(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cell  int // from the first cell of [m]
		opens bool
	}{
		{"before", -1, false}, {"[", 0, true}, {"m", 1, true}, {"]", 2, true}, {"after", 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := splitWorkspace(t)
			seedMarshalCandidates(t, []pickerCand{{provider: "codex", left: 42, known: true}, {provider: "claude"}})
			lines, split := splitFrameOf(t, w, 140, 40)
			title := []rune(lines[split.titles])
			if split.pick < 0 || string(title[split.pick:split.pick+3]) != "[m]" {
				t.Fatalf("[m] is not at column %d of %q", split.pick, string(title))
			}
			press := KeyEvent{Type: KeyMouse, MouseRow: split.titles + 1, MouseColumn: split.pick + tc.cell + 1}
			w.handleTerminalKey(t.Context(), press)
			if w.marshalPickerOpen() != tc.opens || w.nativeChatFocused() == tc.opens {
				t.Fatalf("picker open %t, chat has the keyboard %t", w.marshalPickerOpen(), w.nativeChatFocused())
			}
			press.MouseRelease = true
			w.handleTerminalKey(t.Context(), press)
			if w.marshalPickerOpen() != tc.opens {
				t.Fatal("letting go of the button changed the picker")
			}
			if text := plainFrame(w, 140, 40); strings.Contains(text, "WHO PLANS?") != tc.opens {
				t.Fatalf("picker on screen, want %t:\n%s", tc.opens, text)
			}
		})
	}
}

// TestSplitFrameFitsSmallWindows: in a narrow or very low window the frame has
// exactly the size of the window, the cursor is inside it, and the mouse finds
// only what is really painted.
func TestSplitFrameFitsSmallWindows(t *testing.T) {
	for _, size := range [][2]int{
		{101, 24}, {100, 24}, {80, 24}, {60, 20}, {44, 12}, {40, 12}, {38, 12}, {36, 12}, {20, 10}, {5, 10}, {3, 5}, {2, 5}, {1, 5}, // narrow
		{140, 6}, {140, 5}, {140, 4}, {140, 3}, {140, 2}, {140, 1}, {40, 3}, {3, 1}, {1, 1}, // low
	} {
		for _, focused := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d chat has the keyboard %t", size[0], size[1], focused), func(t *testing.T) {
				cols, rows := size[0], size[1]
				w := splitWorkspace(t)
				w.focusNativeChat(focused)
				lines, row, col := w.frameLines(cols, rows)
				if len(lines) != rows {
					t.Fatalf("%d rows in a window of %d", len(lines), rows)
				}
				for i, line := range lines {
					if got := uniseg.StringWidth(StripANSI(line)); got != cols {
						t.Errorf("row %d is %d columns wide, want %d: %q", i, got, cols, line)
					}
				}
				if row < 1 || row > rows || col < 1 || col > cols {
					t.Errorf("cursor at row %d, column %d", row, col)
				}
				split := w.dock.split.Load()
				if cols < 3 {
					if split != nil {
						t.Fatal("a chat is beside the Board without a column for each")
					}
					return
				}
				if split == nil {
					t.Fatal("the chat left the frame")
				}
				// The title row gives way first, then the vitals row.
				wantTitles, wantTop := 1, 2
				if rows < 4 {
					wantTitles, wantTop = -1, min(rows-1, 1)
				}
				if split.titles != wantTitles || split.top != wantTop || split.chatW < 1 || split.chatW > cols-2 {
					t.Fatalf("parts of the frame: %+v", *split)
				}
				if split.pick >= 0 {
					title := []rune(StripANSI(lines[split.titles]))
					if split.pick+3 > split.chatW || string(title[split.pick:split.pick+3]) != "[m]" {
						t.Errorf("[m] is not at column %d of %q", split.pick, string(title))
					}
				}
			})
		}
	}
}

// TestPlainTextTitleRow: the plain-text theme's title row is ASCII without
// colour, names the side that has the keyboard, and keeps its columns when the
// keyboard moves.
func TestPlainTextTitleRow(t *testing.T) {
	w := splitWorkspace(t)
	w.theme = NewTheme(ThemeNoColor, false, false)
	pick := -1
	for _, focused := range []bool{false, true, false} {
		w.focusNativeChat(focused)
		lines, _, _ := w.frameLines(180, 40)
		split := w.dock.split.Load()
		if split == nil || split.titles != 1 || split.pick < 0 {
			t.Fatalf("no title row with [m]: %+v", split)
		}
		row := lines[split.titles]
		if strings.ContainsFunc(row, func(r rune) bool { return r > '~' || r < ' ' }) {
			t.Fatalf("not plain text: %q", row)
		}
		left, right := row[:split.chatW], row[split.chatW+1:]
		chatMark, boardMark := " F11 to type .", " > KEYS HERE ."
		if focused {
			chatMark, boardMark = boardMark, chatMark
		}
		if !strings.HasPrefix(left, chatMark) || !strings.HasPrefix(right, boardMark+" BOARD") || row[split.chatW] != '|' {
			t.Fatalf("chat has the keyboard %t: %q", focused, row)
		}
		if !strings.Contains(right, "F11 / Alt+Left chat") || row[split.pick:split.pick+3] != "[m]" {
			t.Fatalf("missing words in %q", row)
		}
		if pick >= 0 && split.pick != pick {
			t.Fatalf("[m] moved from column %d to %d", pick, split.pick)
		}
		pick = split.pick
	}
}
