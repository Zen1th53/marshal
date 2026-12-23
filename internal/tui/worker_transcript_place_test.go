package tui

import (
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

func TestWorkerViewKeepsItsPlaceWhileScrolledBack(t *testing.T) {
	view := &workerTranscript{}
	for i := range workerTranscriptKept {
		view.add(fmt.Sprint(i))
	}
	view.back.Store(true)
	view.add("one more")
	if view.left != 0 || view.lines[0] != "0" {
		t.Fatalf("scrolled back: %d lines were taken from under the reader", view.left)
	}
	view.back.Store(false)
	view.add("and one")
	if view.left != 2 || len(view.lines) != workerTranscriptKept {
		t.Fatalf("at the end: %d left out, %d kept", view.left, len(view.lines))
	}
}

func TestPaletteMovesWithShiftAndAnArrow(t *testing.T) {
	cp := NewCommandPalette(NewTheme(ThemeNoColor, false, false), boardPaletteActions(nil))
	cp.Open()
	cp.HandleKey(ParseKey([]byte("\x1b[1;2B")))
	if cp.selected != 1 {
		t.Fatalf("Shift+Down: row %d", cp.selected)
	}
	cp.HandleKey(ParseKey([]byte("\x1b[1;2A")))
	if cp.selected != 0 {
		t.Fatalf("Shift+Up: row %d", cp.selected)
	}
}

func TestFailedTurnIsAProviderErrorAndAStoppedOneIsNot(t *testing.T) {
	w := &Workspace{}
	w.chat.tr = &quietChat{}
	w.chat.status = "live"
	end := func(text string) string {
		w.applyChatEvent(chattransport.Event{Kind: chattransport.EventResult, IsError: true, Text: text})
		return w.chatSessionNow().erred
	}
	if got := end("overloaded"); got != "overloaded" {
		t.Fatalf("failed turn: %q", got)
	}
	w.chat.view.Append(chat.Entry{Role: chat.You, Text: "again"})
	if got := end("interrupted"); got != "" {
		t.Fatalf("stopped turn: %q", got)
	}
}
