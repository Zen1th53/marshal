//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// paintedConsole is what the terminal shows now. frameLinesFull composes a
// fresh frame, so it cannot see a missing repaint.
func paintedConsole(w *Workspace) string {
	return StripANSI(strings.Join(w.screen.prev, "\n"))
}

func requirePaintedConsole(t *testing.T, w *Workspace, focus string) string {
	t.Helper()
	text := paintedConsole(w)
	last := StripANSI(w.screen.prev[len(w.screen.prev)-1])
	if w.consoleMount == nil || !strings.HasPrefix(last, " "+focus+" ") || strings.Contains(text, "From you  ") {
		t.Fatalf("the Console in %s is not on screen:\n%s", focus, text)
	}
	return text
}

func TestConsoleKeysStrayKeepsConsole(t *testing.T) {
	// With an engine missing, its card is on screen and c copies a command.
	fakeProviderCLIs(t, "claude", "codex", "agy", "opencode")
	w := consoleStatusWorkspace(t)
	typeConsoleView(t, w, t.Context(), "/view console")
	statusPress(t, w, "\t")
	c := newTypingClock(t)
	for _, key := range []string{"z", "x", "c"} {
		note := key + " does nothing here"
		if typeOnBoard(w, c, key, 2*time.Second) {
			t.Fatal("unexpected exit")
		}
		// The key waits out the typing delay, then the loop runs it.
		for len(w.uiEvents) > 0 {
			(<-w.uiEvents)()
		}
		if text := requirePaintedConsole(t, w, "KEYS"); strings.Count(text, note) != 1 {
			t.Fatalf("no answer for %s:\n%s", key, text)
		}
		statusPress(t, w, "\x1b")
		if text := requirePaintedConsole(t, w, "KEYS"); strings.Contains(text, note) {
			t.Fatalf("Esc left the answer on screen:\n%s", text)
		}
	}
}

func TestConsoleKeysAnswerInType(t *testing.T) {
	w := consoleStatusWorkspace(t)
	typeConsoleView(t, w, t.Context(), "/view console")
	w.setOutput("Saved for later.", false)
	if text := requirePaintedConsole(t, w, "TYPE"); !strings.Contains(text, "Saved for later.") {
		t.Fatalf("answer missing:\n%s", text)
	}
	statusPress(t, w, "\x1b")
	if text := requirePaintedConsole(t, w, "KEYS"); strings.Contains(text, "Saved for later.") {
		t.Fatalf("Esc kept the answer:\n%s", text)
	}
}

// The card that takes the keys is the card on screen, before and after Esc.
func TestConsoleKeysStrayKeepsCard(t *testing.T) {
	w, _ := firstUseShell(t)
	c := enterFirstUse(t, w)
	statusPress(t, w, "\t", "z")
	text := requirePaintedConsole(t, w, "KEYS")
	if !strings.Contains(text, "Engines on this machine") || !strings.Contains(text, "z does nothing here") || !c.firstView.Focused {
		t.Fatalf("a stray key hid the card:\n%s", text)
	}
	statusPress(t, w, "\x1b")
	if text := requirePaintedConsole(t, w, "KEYS"); !strings.Contains(text, "Engines on this machine") {
		t.Fatalf("Esc hid the card:\n%s", text)
	}
	statusPress(t, w, "1")
	w.workers.wg.Wait()
	w.renderFullView()
	if text := requirePaintedConsole(t, w, "KEYS"); !strings.Contains(text, "Check complete") {
		t.Fatalf("Check again did not act on the visible card:\n%s", text)
	}
}

func TestConsoleKeysWorkModeQuestion(t *testing.T) {
	for key, mode := range map[string]marshal.WorkMode{"a": marshal.WorkModeAuto, "M": marshal.WorkModeManual} {
		st, w := settingsWorkspace(t)
		w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
		w.screen = NewScreen(w.terminal)
		w.theme = NewTheme(ThemeNoColor, true, false)
		w.homeBoard = true
		w.endOpening()
		w.refreshBoardSettings(t.Context())
		typeConsoleView(t, w, t.Context(), "/view console")
		w.renderFullView()
		const question = "[a/A] Auto · [m/M] Manual"
		if text := requirePaintedConsole(t, w, "TYPE"); !strings.Contains(text, "Tab, then "+question) || strings.Contains(text, "Nothing waits on you.") {
			t.Fatalf("a new project does not ask in TYPE:\n%s", text)
		}
		statusPress(t, w, "\t")
		if text := requirePaintedConsole(t, w, "KEYS"); !strings.Contains(text, question) || strings.Contains(text, "Tab, then") {
			t.Fatalf("a new project does not ask in KEYS:\n%s", text)
		}
		statusPress(t, w, key)
		record, err := st.GetMarshalSettings(t.Context(), w.projectID)
		if err != nil || record.Revision != 1 || record.Value.WorkMode != mode {
			t.Fatalf("%s stored %q at revision %d, error %v", key, record.Value.WorkMode, record.Revision, err)
		}
		if text := requirePaintedConsole(t, w, "KEYS"); strings.Contains(text, question) || strings.Contains(text, "choose mode") {
			t.Fatalf("the answered question stayed:\n%s", text)
		}
	}
}

// A waiting card and a stray key's answer leave the question on screen.
func TestConsoleKeysWorkModeBesideCards(t *testing.T) {
	for _, card := range []string{"Engines on this machine", "one.example"} {
		w, _ := firstUseShell(t)
		enterFirstUse(t, w)
		if card == "one.example" {
			dvInbox(w, card)
		}
		statusPress(t, w, "\t", "z")
		for _, size := range [][2]int{{48, 30}, {80, 24}, {120, 40}} {
			lines, _, _ := w.frameLinesFull(size[0], size[1])
			text := strings.Join(strings.Fields(consoleFirstUseText(lines)), " ")
			for _, want := range []string{card, "[a/A] Auto · [m/M] Manual", "z does nothing here", "KEYS"} {
				if !strings.Contains(text, want) {
					t.Errorf("%v lacks %q:\n%s", size, want, consoleFirstUseText(lines))
				}
			}
			if len(lines) != size[1] {
				t.Errorf("%d rows at %v", len(lines), size)
			}
			for _, line := range lines {
				if VisibleLen(line) != size[0] {
					t.Errorf("width %d at %v: %q", VisibleLen(line), size, line)
				}
			}
		}
	}
}

func TestConsoleKeysHelpWheneverAdvertised(t *testing.T) {
	for name, prepare := range map[string]func(*Workspace){
		"mode not chosen": func(w *Workspace) { w.boardSettings.chooseWorkMode = true },
		"waiting card":    func(w *Workspace) { dvInbox(w, "one.example") },
		"status editor":   func(w *Workspace) { statusPress(t, w, "S") },
		"nothing waits":   func(*Workspace) {},
	} {
		w := consoleStatusWorkspace(t)
		typeConsoleView(t, w, t.Context(), "/view console")
		statusPress(t, w, "\t")
		prepare(w)
		w.renderFullView()
		if text := requirePaintedConsole(t, w, "KEYS"); !strings.Contains(text, "? keys") {
			t.Fatalf("%s: help is not advertised:\n%s", name, text)
		}
		statusPress(t, w, "?")
		if text := paintedConsole(w); !w.boardHelp.Load() || !strings.Contains(text, "switch between typing") {
			t.Errorf("%s: ? opened no help:\n%s", name, text)
			continue
		}
		statusPress(t, w, "\x1b")
		if text := requirePaintedConsole(t, w, "KEYS"); w.boardHelp.Load() || strings.Contains(text, "switch between typing") {
			t.Errorf("%s: Esc kept the help:\n%s", name, text)
		}
	}
}
