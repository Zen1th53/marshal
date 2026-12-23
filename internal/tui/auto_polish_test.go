package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

func TestAutoPolishWorkCounts(t *testing.T) {
	for _, tc := range []struct {
		build, review int
		want          string
	}{
		{2, 1, "2 building · 1 reviewing"},
		{0, 3, "0 building · 3 reviewing"},
		{0, 0, "0 building · 0 reviewing"},
	} {
		in := flowIn{hasRun: true}
		b := &in.v.board
		b.Run.ID, b.Run.State, b.Run.Running = "run", marshal.Dispatching, 3
		for range tc.build {
			b.Lanes = append(b.Lanes, boardmodel.Lane{State: boardmodel.LaneWorking})
		}
		for range tc.review {
			b.Tasks = append(b.Tasks, boardmodel.TaskRow{State: boardmodel.TaskReview})
		}
		// A stale running total and the review pane must not inflate building.
		b.Lanes = append(b.Lanes, boardmodel.Lane{State: boardmodel.LaneReview})
		vitals, _ := in.v.vitalsLine(160)
		top := flowTop(in)
		view := vm.Board{Top: top}
		var runLines []string
		for _, line := range runWorkLines(in.v, view, time.Now()) {
			runLines = append(runLines, line.text)
		}
		for _, line := range []string{vitals, in.v.homeHeader(top, 160), homeWork(view), strings.Join(runLines, "\n")} {
			if !strings.Contains(StripANSI(line), tc.want) {
				t.Errorf("want %q in %q", tc.want, StripANSI(line))
			}
		}
	}
}

func TestAutoPolishNextDefault(t *testing.T) {
	for _, event := range []KeyEvent{{Type: KeyEnter}, {Type: KeyRune, Rune: 'y'}} {
		w, _ := autoPolishChat(t)
		w.focusNativeChat(false)
		w.openNext(boardmodel.RunHead{ID: "run", State: marshal.Closed, Done: 1, Total: 1})
		if !w.openDecisionFocus(focusDecision) {
			t.Fatal("completion card unavailable")
		}
		card := w.boardV2().Decision
		if got := strings.Join(decisionPaneLinesFor(*card, false, archReviewState{}), "\n"); !strings.Contains(got, "Enter: new goal") {
			t.Errorf("completion card does not name the default: %s", got)
		}
		if !w.handleDecisionFocusKey(event) || w.currentNext() != nil || !w.nativeChatFocused() {
			t.Fatalf("key %+v did not take the new-goal action", event)
		}
	}
}

func TestAutoPolishNativeChatFocusAndCommand(t *testing.T) {
	w, tr := autoPolishChat(t)
	for _, mode := range []ThemeMode{ThemeDefault, ThemeLight} {
		w.theme = NewTheme(mode, true, true)
		for _, chatFocused := range []bool{true, false} {
			w.focusNativeChat(chatFocused)
			lines, _, _ := w.frameLines(160, 35)
			plain := StripANSI(strings.Join(lines, "\n"))
			want := "KEYS HERE · BOARD"
			if chatFocused {
				want = "KEYS HERE · MARSHAL CHAT"
			}
			if !strings.Contains(plain, want) || strings.Count(plain, "KEYS HERE") != 1 {
				t.Errorf("%s, chat focused=%t: missing unique %q", mode, chatFocused, want)
			}
		}
	}
	w.focusNativeChat(true)
	const cmd = "/marshal status"
	var got string
	old := commandSeen
	commandSeen = func(command string) { got = command }
	t.Cleanup(func() { commandSeen = old })
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: cmd, At: time.Now()})
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter})
	if got != cmd || tr.count() != 0 || w.nativeChatFocused() {
		t.Fatalf("command=%q, provider turns=%d", got, tr.count())
	}
}

func autoPolishChat(t *testing.T) (*Workspace, *typedChatTransport) {
	w := quitTestWorkspace(t)
	w.workDir = t.TempDir()
	tr := &typedChatTransport{}
	w.chat.tr, w.chat.provider, w.chat.status = tr, "claude", "live"
	t.Cleanup(func() { w.chat.tr = nil; w.Close() })
	return w, tr
}
