//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// webWindow is a computer with a display and a browser that notes the links.
func webWindow(t *testing.T) (opened func() []string) {
	t.Helper()
	opened = webBoardSeams(t)
	before := v2GOOS
	t.Cleanup(func() { v2GOOS = before })
	v2GOOS = "darwin"
	return opened
}

func openedOnce(t *testing.T, w *Workspace, opened func() []string) {
	t.Helper()
	pumpUntil(t, w, "the page in the browser", func() bool { return len(opened()) > 0 })
	if got := opened(); len(got) != 1 || webLink.FindString(got[0]) != got[0] {
		t.Fatalf("opened %v, want one fresh link", got)
	}
}

// One click on Web in the status line opens the page, in a narrow window too.
func TestClickWebInTheStatusLine(t *testing.T) {
	for _, cols := range []int{63, 80, 140} {
		opened := webWindow(t)
		w := consoleStatusWorkspace(t)
		mountPanelConsole(t, w, "owner")
		lines, _, _ := w.frameLines(cols, 40)
		last := StripANSI(lines[len(lines)-1])
		if !strings.Contains(last, " Web ") {
			t.Fatalf("%d columns, no Web in %q", cols, last)
		}
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: len(lines), MouseColumn: VisibleLen(last[:strings.Index(last, " Web ")]) + 2})
		openedOnce(t, w, opened)
		if out := w.GetUIState().LastOutput; !strings.Contains(out, "opening in your browser") {
			t.Fatalf("answer %q", out)
		}
	}
}

func TestClickWebInActions(t *testing.T) {
	opened := webWindow(t)
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	pressCell(t, w, "Actions", 0)
	pressCell(t, w, "Open the Web page", 0)
	openedOnce(t, w, opened)
}

// The card comes in front of a merge that waits, has one button, and one click
// opens the page and closes the card. The merge is not answered by it.
func TestClickOpensTheWebPageCard(t *testing.T) {
	opened := webWindow(t)
	w, _ := waitingConsole(t, true)
	waitingManual(w, marshal.HandedIn)
	waitingFrame(w, 120, 40)
	w.offerWebPage()
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "The Web page of this project") || !strings.Contains(text, "1 of 2") ||
		strings.Contains(text, "[Open the Web page]") {
		t.Fatalf("the card is not in front:\n%s", text)
	}
	if b := w.webBoardFrame(); b.Decision != nil && b.Decision.Kind == waitsWeb {
		t.Fatal("the Web shows its own card")
	}
	row, col := cellOf(t, w, 120, 40, "Open the Web page", 0)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col})
	openedOnce(t, w, opened)
	if text := waitingFrame(w, 120, 40); strings.Contains(text, "The Web page of this project") || !strings.Contains(text, "order-1") {
		t.Fatalf("after the click:\n%s", text)
	}
	w.offerWebPage()
	if w.webPageOffer() == "" {
		t.Fatal("asked again, no card")
	}
}

// The host raises the card. The browser opens from the window that was clicked, and
// the card goes in every window.
func TestWebPageCardOfTheHost(t *testing.T) {
	opened := webWindow(t)
	pair := attachedWindows(t)
	host := pair.board.workspace
	host.offerWebPage()
	one, first := pair.open(true)
	two, second := pair.open(true)
	waitForCrashReport(t, "the card in both windows", func() bool {
		one.readHostView(t.Context(), first)
		two.readHostView(t.Context(), second)
		return one.webPageOffer() != "" && two.webPageOffer() == one.webPageOffer()
	})
	one.UseHostBoard(func(context.Context) (string, error) {
		return "http://127.0.0.1:4000/?t=" + strings.Repeat("a", 43), nil
	})
	a := &consoleAttention{w: one}
	a.sync(true, KeyEvent{})
	a.dock.Render(console.ThreadView{Cols: 100, Rows: 20})
	if d := a.dock.Target(); d.Kind != waitsWeb {
		t.Fatalf("in front: %q", d.Kind)
	}
	one.openWebBoardKey()
	openedOnce(t, one, opened)
	waitForCrashReport(t, "the card to go", func() bool {
		two.readHostView(t.Context(), second)
		return host.webPageOffer() == "" && two.webPageOffer() == ""
	})
	time.Sleep(50 * time.Millisecond)
	if len(opened()) != 1 {
		t.Fatalf("the host opened a browser too: %v", opened())
	}
}
