package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The words around a sign-in: the line under From you, the key in the Console,
// the line above the provider's program, and what is said after it.
func TestSignInWords(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	t.Cleanup(func() { v2Cards.Delete(w) })
	w.terminal = shownTerminal()
	w.uiEvents = make(chan func(), 1)
	b := vm.Board{NowLine: vm.NowLine{FromYou: "nothing", FromYouOK: true}, Ready: vm.Readiness{Checks: []vm.Check{
		{Label: "Marshal", Text: "claude is ready"},
		{Label: "Workers", Text: "codex is installed but not signed in"},
		{Label: "Workers", Text: "agy is installed but not signed in"},
	}}}
	w.addV2ReadyActions(&b.Ready)
	if got := b.Ready.Checks[1].Hint; got != "run codex login in a terminal · g opens it here" {
		t.Errorf("the check says %q", got)
	}
	if got := b.Ready.Checks[2].Hint; got != "" {
		t.Errorf("only one row has the key, the other says %q", got)
	}
	if line, waits := homeFromYou(b, homePrimary{}); line != "codex is not signed in — g signs in here" || !waits {
		t.Errorf("From you: %q, %v", line, waits)
	}
	if line, _ := homeFromYou(b, homePrimary{}, true); line != "codex is not signed in — F11 to the Board, then g signs in here" {
		t.Errorf("From you, from the chat: %q", line)
	}
	for keys, want := range map[bool]string{true: "codex is not signed in · g signs in here", false: "codex is not signed in · Tab, then g signs in here"} {
		c := &consoleStatus{keys: keys, attention: consoleAttention{w: w}}
		if got := c.signInNote(b); got != want {
			t.Errorf("the Console says %q, want %q", got, want)
		}
	}
	// Something that waits for the owner comes first.
	b.NowLine.FromYou, b.NowLine.FromYouOK = "Accept the plan", false
	if line, _ := homeFromYou(b, homePrimary{}); strings.Contains(line, "signed in") {
		t.Errorf("the sign-in hides what waits: %q", line)
	}

	for provider, want := range map[string]struct{ intro, hint string }{
		"codex":    {"codex's own program: codex login · the Board comes back when it ends · Ctrl+C leaves it", "run codex login in a terminal"},
		"opencode": {"opencode's own program: opencode auth login · the Board comes back when it ends · Ctrl+C leaves it", "run opencode auth login in a terminal"},
		"claude":   {"", "run claude once in a terminal and sign in"},
		"agy":      {"agy's own program: sign in there, then leave it to come back to the Board", "run agy once in a terminal and sign in"},
	} {
		argv := map[string][]string{"codex": {"codex", "login"}, "opencode": {"opencode", "auth", "login"}, "agy": {"agy"}}[provider]
		if want.intro != "" && signInIntro(provider, argv) != want.intro {
			t.Errorf("above the program: %q", signInIntro(provider, argv))
		}
		if got := signInHint(provider); got != want.hint {
			t.Errorf("%s: %q", provider, got)
		}
	}

	ClearAuthPreflightObservations()
	t.Cleanup(ClearAuthPreflightObservations)
	stopped := errors.New("codex was stopped")
	if said, err := signInResult("codex", stopped); said != "" || err == nil || err.Error() != "codex's sign-in did not finish: codex was stopped" {
		t.Errorf("a stopped program: %q, %v", said, err)
	}
	if said, err := signInResult("codex", nil); err != nil || said != "codex's sign-in program ended. Marshal cannot ask codex whether it is signed in now; it shows when codex is used next. A message that was refused is not sent again by itself." {
		t.Errorf("not known: %q, %v", said, err)
	}
	RecordAuthPreflightObservation(AuthObservation{Provider: "codex", Status: "SIGNED_IN"})
	if said, err := signInResult("codex", stopped); err != nil || said != "codex is signed in." {
		t.Errorf("signed in: %q, %v", said, err)
	}
	if !slices.ContainsFunc(b.Ready.Actions, func(k vm.Key) bool { return k.Key == "g" && k.Label == "sign in to codex" }) {
		t.Errorf("the keys: %+v", b.Ready.Actions)
	}
}
