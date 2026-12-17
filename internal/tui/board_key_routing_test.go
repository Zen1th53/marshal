package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// A Board letter acts on the Board or does nothing; it is never typed into
// the line to the Marshal unless s opened that line. Before, a letter no key
// took (o with no card, x, a view's unused q) started a message: "to the
// Marshal › o", and every Board key after it was typed too.
func TestBoardLettersNeverTypeIntoTheSayLine(t *testing.T) {
	ctx := context.Background()
	w := quitTestWorkspace(t)
	for _, r := range []rune{'x', 'o', 'v', 'l'} {
		w.handleTerminalKey(ctx, runeKey(r))
		if w.composing() {
			t.Fatalf("%c on the home was typed into the line: %q", r, w.composer.Text())
		}
	}
	if a := quitAnswer(w); !strings.Contains(a, "does nothing here") {
		t.Fatalf("a stray letter left the footer %q", a)
	}

	// A view (Providers) leaves o and q to the Board: o says nothing waits,
	// q asks before leaving.
	w.provView.Store(true)
	w.handleTerminalKey(ctx, runeKey('o'))
	if w.composing() || !strings.Contains(quitAnswer(w), "Nothing waits for you") {
		t.Fatalf("o in a view: line %q, footer %q", w.composer.Text(), quitAnswer(w))
	}
	if w.handleTerminalKey(ctx, runeKey('q')) || !answerQuitAfterSettle(t, w) {
		t.Fatal("q in a view with nothing running did not quit")
	}

	// s still opens the line, and then letters are words.
	w = quitTestWorkspace(t)
	w.handleTerminalKey(ctx, runeKey('s'))
	for _, r := range "hi o" {
		w.handleTerminalKey(ctx, runeKey(r))
	}
	if got := w.composer.Text(); got != "hi o" {
		t.Fatalf("after s the line holds %q, want %q", got, "hi o")
	}
	// / still starts a command.
	w = quitTestWorkspace(t)
	w.handleTerminalKey(ctx, runeKey('/'))
	w.handleTerminalKey(ctx, runeKey('h'))
	if got := w.composer.Text(); got != "/h" {
		t.Fatalf("after / the line holds %q", got)
	}
}

// Enter on a page shows the selected row in full and never opens the
// Marshal chat: before, Enter on a task row in the Run view moved the keys to
// the chat with nothing on the page changing, and the next key was typed
// into the chat.
func TestEnterOnAPageRowShowsItAndNeverOpensTheChat(t *testing.T) {
	w := quitTestWorkspace(t)
	w.boardUI.homePage = homePageRun
	w.boardUI.homePageState.sel = "task:order-1"
	if !w.handleHomeKey(KeyEvent{Type: KeyEnter}) {
		t.Fatal("Enter on the Run view was not taken")
	}
	if a := quitAnswer(w); !strings.HasPrefix(a, "Enter:") {
		t.Fatalf("Enter on a row the board does not hold answered %q", a)
	}

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	b := homeBusy()
	text := pageRowDetails(b, "task:T04", now)
	for _, want := range []string{"Task T04 · waiting", "export", "waits: waits for T03"} {
		if !strings.Contains(text, want) {
			t.Errorf("task details lack %q:\n%s", want, text)
		}
	}
	if pageRowDetails(b, "approval:ap-1", now) == "" || pageRowDetails(b, "lane:claude-1", now) == "" {
		t.Error("approval or lane row shows nothing")
	}
}

// Every readiness row is its own selection: rows sharing a label (one
// Workers row per provider) were all marked selected at once, and v on one
// was typed into a hidden line instead of checking that provider.
func TestReadinessRowsSelectOneAtATime(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
	b := homeBusy()
	b.Ready.Checks = []vm.Check{
		{Mark: "warn", Label: "Workers", Text: "claude is installed, not checked yet", Tag: "check", Hint: "v checks it (one model call)"},
		{Mark: "warn", Label: "Workers", Text: "agy is installed, not checked yet", Tag: "check", Hint: "v checks it (one model call)"},
		{Mark: "ok", Label: "Workers", Text: "codex · up to 4 at once", Tag: "ready"},
	}
	st := &pageState{}
	frame := strings.Join(renderHomePage(v, b, homePageReady, st, 120, 40), "\n")
	if n := strings.Count(frame, "▸"); n != 1 {
		t.Fatalf("%d rows marked selected, want 1:\n%s", n, frame)
	}
	seen := map[string]bool{}
	for _, id := range st.ids {
		if seen[id] {
			t.Fatalf("readiness row id %q repeats", id)
		}
		seen[id] = true
	}
	c, ok := readinessCheck(b, st.ids[1])
	if !ok || !strings.HasPrefix(c.Text, "agy ") {
		t.Fatalf("second row = %+v, %v", c, ok)
	}
	// v checks the provider the selected row names, and only a row that
	// offers the check.
	for i, want := range []string{"claude", "agy", ""} {
		if got := readinessProvider(b, st.ids[i]); got != want {
			t.Errorf("v on row %d checks %q, want %q", i, got, want)
		}
	}
}

// The Web Board key works from a view too, and is never typed.
func TestWebBoardKeyFromAView(t *testing.T) {
	opened := make(chan string, 1)
	orig := webBoardOpen
	t.Cleanup(func() { webBoardOpen = orig })
	webBoardOpen = func(_ context.Context, u string) error {
		opened <- u
		return nil
	}
	// A computer with a display, so w opens the browser here too.
	origOS := v2GOOS
	t.Cleanup(func() { v2GOOS = origOS })
	v2GOOS = "darwin"
	w := quitTestWorkspace(t)
	defer w.Close()
	w.provView.Store(true)
	w.handleTerminalKey(context.Background(), runeKey('w'))
	if w.composing() {
		t.Fatalf("w in a view was typed: %q", w.composer.Text())
	}
	if a := quitAnswer(w); !strings.Contains(a, "Web Board") {
		t.Fatalf("w in a view answered %q", a)
	}
	select {
	case link := <-opened:
		if webLink.FindString(link) != link {
			t.Fatalf("w from a view opened %q, want the standard Web Board link", link)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("w in a view did not open the Web Board")
	}
}

// v on the Readiness page never reaches the line to the Marshal.
func TestReadinessVNeverTypes(t *testing.T) {
	w := quitTestWorkspace(t)
	w.runBoardAction(t.Context(), "home.ready")
	if w.boardUI.homePage != homePageReady {
		t.Fatal("Readiness did not open")
	}
	w.handleTerminalKey(context.Background(), runeKey('v'))
	if w.composing() {
		t.Fatalf("v on Readiness was typed: %q", w.composer.Text())
	}
	if a := quitAnswer(w); !strings.Contains(a, "/provider check <name>") {
		t.Fatalf("v with no provider row selected answered %q", a)
	}
}
