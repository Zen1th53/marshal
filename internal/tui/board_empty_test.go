//go:build linux

package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
)

// firstUseVisual is the first-use card of project "demo" at a fixed time:
// codex verified, claude waiting for its first verify, agy in a limit
// window, opencode not installed, and one message queued for a busy chat.
func firstUseVisual(th *Theme, now time.Time) boardVisual {
	return boardVisual{
		now: now, theme: th, edition: "Marshal", empty: true, marshalLeads: true, project: "demo", focus: layout.Tasks,
	}
}

// A fresh project opens on the Board, never the classic screen; /view
// classic still reaches the classic screen and /view board comes back.
func TestFirstUseBoardIsTheDefaultScreen(t *testing.T) {
	w := emptyBoardWorkspace(t)
	// Closing waits for the background readiness probe the paint starts.
	defer w.Close()
	if !w.boardVisible() {
		t.Fatal("the Board is not the screen with no run")
	}
	// Board v2's first screen: CHECKING until the first provider probe, then
	// YOUR TURN while no planner can run (never READY), the readiness
	// checklist, and say-what-to-build leading the key bar.
	lines, _, _ := w.frameLinesFull(120, 40)
	text := StripANSI(strings.Join(lines, "\n"))
	if !idleBeforePlannerReady(lines0(text)) || !strings.Contains(text, "Now  ") || !strings.Contains(text, "⏎ chat") {
		t.Fatalf("no home screen:\n%s", text)
	}
	for _, old := range []string{"Talk to the Marshal: /marshal chat", "Native sessions", "ULTRA ACTIVE"} {
		if strings.Contains(text, old) {
			t.Fatalf("classic screen text %q on the Board:\n%s", old, text)
		}
	}
	if got := w.setBoardView(true); !strings.Contains(got, "classic") {
		t.Fatal(got)
	}
	lines, _, _ = w.frameLinesFull(120, 40)
	if strings.Contains(StripANSI(strings.Join(lines, "\n")), "READINESS") || w.boardVisible() {
		t.Fatal("/view classic still shows the Board")
	}
	if got := w.setBoardView(false); got != "View: Board." {
		t.Fatalf("/view board: %q", got)
	}
	if !w.boardVisible() {
		t.Fatal("/view board did not return to the Board")
	}
}

// fakeVerifySource is a Providers source that records verifies.
type fakeVerifySource struct {
	mu        sync.Mutex
	providers []store.ProviderStatus
	verified  chan string
}

// set changes the overview; a check in the background may be reading it.
func (f *fakeVerifySource) set(providers ...store.ProviderStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.providers = providers
}

func (f *fakeVerifySource) ProviderOverview(context.Context) ([]store.ProviderStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.providers, nil
}
func (f *fakeVerifySource) VerifyHarness(_ context.Context, provider, _ string) (string, error) {
	f.verified <- provider
	return "Verified " + provider, nil
}
func (f *fakeVerifySource) RouteTask(context.Context, string, string) (string, error) {
	return "", nil
}

// TestPTYFreshProjectReturnsToTheBoard launches the real binary in a fresh
// project, as `marshal init` then `marshal` leave it: the Board command returns
// to Board v2 from Console, never the classic screen, and s then typing
// writes a message to the Marshal, not Board keys.
func TestPTYFreshProjectReturnsToTheBoard(t *testing.T) {
	// One coding CLI is installed: the launch picker has a single candidate,
	// saves it and stays closed, so the ready screen owns the keys.
	fakeProviderCLIs(t, "codex")
	bin := buildMarshalBinary(t)
	project := initProject(t, bin)
	s := startBoardTUIInProject(t, 40, 140, bin, project, "tui")
	// Since v0.9.2 ("A first run without a quiz") a project whose provider
	// is not checked yet first shows the one sign-in screen; Enter goes on
	// to the Board.
	if s.waitFor("continue to the Board", 3*time.Second) {
		s.send("\r")
	}
	s.mustSee("TYPE")
	s.sendLine("/view board")
	// The home screen: From you, the Marshal on its line, and the key bar.
	s.mustSee("From you  ")
	s.mustSee("Marshal")
	s.mustSee("^K more")
	screen := s.screenText(40, 140)
	for deadline := time.Now().Add(ptyWait(5 * time.Second)); !strings.Contains(screen, "⏎ chat") && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		screen = s.screenText(40, 140)
	}
	if !strings.Contains(screen, "⏎ chat") {
		t.Fatalf("missing chat key on the Board: %s", screen)
	}
	s.mustNotSee("Native sessions")
	s.send("s")
	s.mustSee("to the Marshal ›")
	s.send("build it")
	s.mustSee("build it")
	if strings.Contains(StripANSI(tail(s.output(), 4000)), "ARCHITECTURE") {
		t.Fatal("a letter of the message opened a Board view")
	}
	// Esc drops the message; /view classic still reaches the classic
	// screen.
	s.send("\x1b")
	s.sendLine("/view classic")
	s.mustSee("classic screen")
}
