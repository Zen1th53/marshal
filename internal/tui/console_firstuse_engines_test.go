package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func firstUseSized(w *Workspace, cols, rows int) string {
	lines, _, _ := w.frameLinesFull(cols, rows)
	w.workers.wg.Wait()
	lines, _, _ = w.frameLinesFull(cols, rows)
	return consoleFirstUseText(lines)
}

func firstUseLaunched(w *Workspace) {
	w.launch.mu.Lock()
	w.launch.phase = launchReady
	w.launch.mu.Unlock()
	v2ProbeParts.lead = project.SavedPlanner
}

// With no engine at all the card matters most: a row, a reason and the known
// install text for each, on every size, and keys that do what they say.
func TestConsoleFirstUseNoEngine(t *testing.T) {
	w, dir := firstUseShellWith(t)
	consoleViewCommand(t, w, t.Context(), "/view console")
	statusPress(t, w, "\t")
	for _, size := range [][2]int{{120, 40}, {80, 24}, {48, 30}} {
		text := firstUseSized(w, size[0], size[1])
		for _, want := range []string{"Engines on this machine", "https://claude.ai/install.sh", "https://antigravity.google",
			consoleFirstUseCodex, "https://opencode.ai", "c copy", "2 copy", "3 copy", "4 copy", "1 Check again"} {
			if strings.Count(text, want) != 1 {
				t.Fatalf("%v: want one %q:\n%s", size, want, text)
			}
		}
		if strings.Count(text, " missing") != 4 || strings.Contains(text, "No coding CLI") || strings.Contains(text, "press c") ||
			strings.Contains(text, "Nothing waits on you") {
			t.Fatalf("%v:\n%s", size, text)
		}
	}
	text := firstUseSized(w, 80, 24)
	var copied []string
	webLinkCopy = func(_ *Workspace, text string) (bool, error) {
		copied = append(copied, text)
		return true, nil
	}
	for _, id := range []string{"claude", "agy", "codex", "opencode"} {
		hint := provider.Must(id).InstallHint
		row := consoleFirstUseRow(text, strings.TrimPrefix(hint, "curl -fsSL "))
		key, _, ok := strings.Cut(row[strings.Index(row, " copy")-1:], " ")
		if !ok {
			t.Fatalf("no copy key: %q", row)
		}
		statusPress(t, w, key)
		w.workers.wg.Wait()
		if len(copied) == 0 || copied[len(copied)-1] != hint {
			t.Fatalf("%s copied %q, want %q", key, copied, hint)
		}
		firstUseSized(w, 80, 24)
	}
	statusPress(t, w, "1")
	w.workers.wg.Wait()
	if text = firstUseSized(w, 80, 24); !strings.Contains(text, "Check complete") {
		t.Fatalf("Check again:\n%s", text)
	}

	// A missing required program adds its own row, and still fits.
	if err := os.Remove(filepath.Join(dir, "tmux")); err != nil {
		t.Fatal(err)
	}
	consoleFirstUseInstall(t, dir, "brew", "apt-get", "sudo")
	statusPress(t, w, "1")
	w.workers.wg.Wait()
	text = firstUseSized(w, 80, 24)
	if !strings.Contains(text, "Programs on this machine") || strings.Count(text, " missing") != 5 ||
		!strings.Contains(consoleFirstUseRow(text, "install tmux")+consoleFirstUseRow(text, "install -y tmux"), "c copy") ||
		!strings.Contains(text, "https://claude.ai/install.sh") {
		t.Fatalf("tmux missing too:\n%s", text)
	}
}

// The Web projects the same card, offers Check again, and offers no request
// to open where there is none.
func TestWebFirstUseNoEngine(t *testing.T) {
	w, _ := firstUseShellWith(t)
	setup.Publish(setup.Check())
	b := w.webBoardFrame()
	f := webboard.FromBoard(b)
	if f.Top.Inbox != 1 || !f.Inbox.Setup || f.FirstUse == nil || len(f.FirstUse.Engines) != 4 || webboard.FirstUseBinding(f) == "" {
		t.Fatalf("inbox %+v first use %+v", f.Inbox, f.FirstUse)
	}
	for _, id := range f.Inbox.Open {
		if id != "" {
			t.Fatalf("the notice offers a request that does not exist: %q", id)
		}
	}
	for _, key := range webboard.ActionKeys(f) {
		if strings.Contains(key, "card/open") {
			t.Fatalf("dead action %q", key)
		}
	}
	for _, line := range f.Inbox.Lines {
		if strings.Contains(line, "press") {
			t.Fatalf("the notice names a key: %q", line)
		}
	}
}

// OpenCode alone is a worker, not the Marshal: the others are still missing.
func TestConsoleFirstUseOnlyOpenCode(t *testing.T) {
	w, _ := firstUseShellWith(t, "opencode")
	consoleViewCommand(t, w, t.Context(), "/view console")
	text := firstUseSized(w, 80, 24)
	if strings.Count(text, " missing") != 3 || !strings.Contains(text, "OpenCode (worker only)") || !strings.Contains(text, "https://claude.ai/install.sh") {
		t.Fatalf("only OpenCode:\n%s", text)
	}
}

// Check again looks at PATH: a program that was removed is missing on both
// surfaces, even while a chat it started is still open.
func TestConsoleFirstUseRemovedEngine(t *testing.T) {
	w, dir := firstUseShellWith(t, "codex")
	firstUseLaunched(w)
	if err := w.savePlannerChoice(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	w.tmuxMu.Lock()
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = map[string]*activeTmuxAgent{}
	}
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", state: "running"}
	w.tmuxMu.Unlock()
	w.prov.mu.Lock()
	w.prov.snap = providerSnapshot{Loaded: true, At: time.Now(), Providers: []store.ProviderStatus{{Provider: "codex", VerifiedAt: time.Now()}}}
	w.prov.mu.Unlock()
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot(), Chat: w.v2LiveChat()})
	consoleViewCommand(t, w, t.Context(), "/view console")
	state := func(want string) {
		t.Helper()
		row := consoleFirstUseRow(firstUseSized(w, 80, 24), "Codex")
		web := webboard.FromBoard(w.webBoardFrame()).FirstUse
		for _, e := range web.Engines {
			if e.Label == "Codex" && strings.Contains(row, want) && e.State == want {
				return
			}
		}
		t.Fatalf("codex, want %s: terminal %q, Web %+v", want, row, web.Engines)
	}
	state("ready")
	if err := os.Remove(filepath.Join(dir, "codex")); err != nil {
		t.Fatal(err)
	}
	statusPress(t, w, "\t", "1")
	w.workers.wg.Wait()
	state("missing")
	// The regular look at PATH notices it is back without a key.
	consoleFirstUseInstall(t, dir, "codex")
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot(), Chat: w.v2LiveChat()})
	state("ready")
}

// An engine installed after the start is chosen as at the start, whichever
// look at PATH finds it: nobody is asked.
func TestConsoleFirstUseInstalledLater(t *testing.T) {
	for _, press := range []bool{true, false} {
		w, dir := firstUseShellWith(t)
		firstUseLaunched(w)
		w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
		consoleViewCommand(t, w, t.Context(), "/view console")
		firstUseSized(w, 80, 24)
		consoleFirstUseInstall(t, dir, "codex")
		if press {
			statusPress(t, w, "\t", "1")
		} else {
			w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
		}
		w.workers.wg.Wait()
		text := firstUseSized(w, 80, 24)
		if got := project.SavedPlanner(w.providerRoot()); got != "codex" {
			t.Fatalf("press %v: planner %q:\n%s", press, got, text)
		}
		if b := w.boardV2(); b.Top.Inbox != 0 || strings.Contains(text, "Choose your planner") || strings.Contains(consoleFirstUseRow(text, "Codex"), "missing") {
			t.Fatalf("press %v: inbox %+v:\n%s", press, b.Inbox, text)
		}
	}
}

// Signing in often comes after installing. While no engine can plan the Board
// asks, and it stops asking once one can.
func TestConsoleFirstUseSignedInLater(t *testing.T) {
	w, dir := firstUseShellWith(t)
	firstUseLaunched(w)
	look := func() {
		w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
		w.workers.wg.Wait()
	}
	signedOut := func(out bool) {
		w.v2m.mu.Lock()
		defer w.v2m.mu.Unlock()
		w.v2m.signedOut = map[string]string{}
		if out {
			w.v2m.signedOut[authProviderKey("codex")] = notSignedInReason("codex")
		}
	}
	signedOut(true)
	consoleFirstUseInstall(t, dir, "codex")
	look()
	if b := w.boardV2(); project.SavedPlanner(w.providerRoot()) != "" || len(b.Inbox.Lines) != 1 || !strings.Contains(b.Inbox.Lines[0], "Choose your planner") {
		t.Fatalf("signed out: planner %q inbox %+v", project.SavedPlanner(w.providerRoot()), b.Inbox)
	}
	signedOut(false)
	look()
	if got := project.SavedPlanner(w.providerRoot()); got != "" {
		t.Fatalf("tried again at once: %q", got)
	}
	w.v2m.mu.Lock()
	w.v2m.plannersTriedAt = time.Now().Add(-plannerRetryEvery)
	w.v2m.mu.Unlock()
	look()
	if b := w.boardV2(); project.SavedPlanner(w.providerRoot()) != "codex" || b.Top.Inbox != 0 {
		t.Fatalf("signed in: planner %q inbox %+v", project.SavedPlanner(w.providerRoot()), b.Inbox)
	}
}

// With another engine there, only the notice says that the missing one is the
// chosen Marshal, so the card does not take its place.
func TestConsoleFirstUsePlannerRemoved(t *testing.T) {
	w, dir := firstUseShellWith(t, "claude", "codex")
	firstUseLaunched(w)
	if err := w.savePlannerChoice(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "codex")); err != nil {
		t.Fatal(err)
	}
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	consoleViewCommand(t, w, t.Context(), "/view console")
	if text := firstUseSized(w, 120, 40); !strings.Contains(text, "Your planner codex can't run") || strings.Contains(text, "Engines on this machine") {
		t.Fatalf("planner removed:\n%s", text)
	}
}

// The owner's own choice shows at once, not at the next regular look.
func TestProviderUseClearsPlannerQuestion(t *testing.T) {
	w, _ := firstUseShellWithoutPlanner(t)
	v2ProbeParts.lead = project.SavedPlanner
	if b := w.boardV2(); len(b.Inbox.Lines) != 1 || !strings.Contains(b.Inbox.Lines[0], "Choose your planner") {
		t.Fatalf("inbox %+v", b.Inbox)
	}
	if _, err := w.cmd.Handle(t.Context(), "/provider use claude"); err != nil {
		t.Fatal(err)
	}
	if b := w.boardV2(); b.Top.Inbox != 0 {
		t.Fatalf("the question outlived the choice: %+v", b.Inbox)
	}
}
