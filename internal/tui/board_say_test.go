//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestChatPromptIdle(t *testing.T) {
	const dim, reset = "\x1b[2m", "\x1b[0m"
	for name, tc := range map[string]struct {
		frame string
		idle  bool
	}{
		"bare prompt":         {"codex stub\n> ", true},
		"codex placeholder":   {"header\n\n\x1b[1m›\x1b[0m " + dim + "Ask Codex to do anything" + reset + "\n\n  GPT-5 · 100% left\n", true},
		"codex draft":         {"header\n\x1b[1m›\x1b[0m half typed idea\n\n  GPT-5 · 100% left\n", false},
		"codex working":       {"• Working (12s • esc to interrupt)\n\n› " + dim + "Ask Codex" + reset + "\n", false},
		"claude box idle":     {"╭──────╮\n│ > " + "\x1b[38;5;244m" + "Try \"fix lint\"" + reset + " │\n╰──────╯\n  ? for shortcuts\n", true},
		"claude grey rgb":     {"│ > \x1b[38;2;153;153;153mTry something\x1b[39m │\n", true},
		"claude thinking":     {"✻ Thinking… (esc to interrupt)\n╭──────╮\n│ >  │\n╰──────╯\n", false},
		"claude permission":   {"Do you want to proceed?\n❯ 1. Yes\n  2. No\n", false},
		"claude trust":        {"Do you trust the files in this folder?\n❯ 1. Yes, proceed\n  2. No, exit\n", false},
		"agy trust":           {"Do you trust the contents of this project?\n\n❯ Yes, I trust the contents of this project\n  No, exit\n", false},
		"agy trust bare":      {"Do you trust the contents of this project?\n> \n", false},
		"menu choice":         {"Pick one\n❯ 1. Yes\n", false},
		"no prompt":           {"compiling...\nstill going\n", false},
		"old prompt then out": {"> earlier message\nanswer text\n", false},
		"bright placeholder":  {"› \x1b[97mwhite text\x1b[0m\n", false},
	} {
		if got := chatPromptIdle(tc.frame); got != tc.idle {
			t.Errorf("%s: idle %v, want %v", name, got, tc.idle)
		}
	}
}

func TestChatWaitingFor(t *testing.T) {
	for name, tc := range map[string]struct {
		frame string
		want  chatWait
	}{
		"agy trust prompt": {
			"Do you trust the contents of this project?\n\n/Users/user/project\n\n❯ Yes, I trust the contents of this project\n  No, exit\n",
			chatWaitTrust,
		},
		"claude trust prompt with enter to confirm": {
			"Do you trust the files in this folder?\n❯ 1. Yes, proceed\n  2. No, exit\nEnter to confirm · Esc to exit\n",
			chatWaitTrust,
		},
		"codex trust prompt": {
			"Do you trust the contents of this directory?\n› 1. Yes, continue\nPress enter to continue\n",
			chatWaitTrust,
		},
		"boxed wrapped trust prompt": {
			"╭──────────────────────────╮\n│ Do you trust the         │\n│ contents of this project?│\n│ ❯ Yes                    │\n╰──────────────────────────╯\n",
			chatWaitTrust,
		},
		"claude permission prompt": {
			"Bash command\n  go test ./...\nDo you want to proceed?\n❯ 1. Yes\n  2. No\n",
			chatWaitPermission,
		},
		"codex mcp permission prompt": {
			"Allow the marshal MCP server to run tool marshal_plan_submit?\n› 1. Allow once\n  2. Allow for this session\nenter to submit | esc to cancel\n",
			chatWaitPermission,
		},
		"agy permission prompt": {
			"Allow agy to run shell command?\n❯ Allow once\n  Allow always\n  Deny\n",
			chatWaitPermission,
		},
		"conversational question is not a permission dialog": {
			"compiling...\nHow do you want to proceed?\n",
			chatWaitNone,
		},
		"actively working turn is not a prompt": {
			"Do you trust the contents of this project?\n• Working (12s • esc to interrupt)\n",
			chatWaitNone,
		},
		"draft in prompt": {
			"fake provider\n> my draft\n",
			chatWaitNone,
		},
	} {
		if got := chatWaitingFor(tc.frame); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestChatWaitWords(t *testing.T) {
	got := chatWaitWords("agy", chatWaitTrust, false, false, chatReviewAsk{})
	// v0.9.8 ("a safe first launch"): the trust question is named by
	// chatTrustWords, and keys typed during startup are held back.
	if !strings.Contains(got, "agy asks whether you trust this folder") || !strings.Contains(got, "F11") || !strings.Contains(got, "choose with the keys shown") {
		t.Fatalf("unexpected trust message: %q", got)
	}
	gotQueued := chatWaitWords("agy", chatWaitTrust, true, false, chatReviewAsk{})
	if !strings.Contains(gotQueued, "Your message stays queued") {
		t.Fatalf("queued trust message missing queue notice: %q", gotQueued)
	}
	gotPerm := chatWaitWords("claude", chatWaitPermission, true, false, chatReviewAsk{})
	if !strings.Contains(gotPerm, "Waiting for you: claude asks permission to continue") || !strings.Contains(gotPerm, "F11") {
		t.Fatalf("unexpected permission message: %q", gotPerm)
	}
}

func TestChatNetworkError(t *testing.T) {
	const agyErr = "There was a network issue connecting to the server, please try again"
	for name, tc := range map[string]struct {
		frame  string
		before string
		sent   string
		want   string
	}{
		"agy network error after sent": {
			frame:  "agy\n> build a todo app\n" + agyErr + "\n> \n",
			before: "agy\n> \n",
			sent:   "build a todo app",
			want:   agyErr,
		},
		"wrapped agy network error in narrow pane": {
			frame:  "agy\n> build a todo app\nThere was a network issue connecting to the\nserver, please try again\n> \n",
			before: "agy\n> \n",
			sent:   "build a todo app",
			want:   agyErr,
		},
		"old error above clean retry is ignored": {
			frame:  "agy\n> build a todo app\n" + agyErr + "\n> build a todo app\nDone! I built it.\n> \n",
			before: "agy\n> build a todo app\n" + agyErr + "\n> \n",
			sent:   "build a todo app",
			want:   "",
		},
		"old error above running retry is ignored": {
			frame:  "agy\n> build a todo app\n" + agyErr + "\n> build a todo app\nThinking (esc to interrupt)\n",
			before: "agy\n> build a todo app\n" + agyErr + "\n> \n",
			sent:   "build a todo app",
			want:   "",
		},
		"second error after retry is detected": {
			frame:  "agy\n> build a todo app\n" + agyErr + "\n> build a todo app\n" + agyErr + "\n> \n",
			before: "agy\n> build a todo app\n" + agyErr + "\n> \n",
			sent:   "build a todo app",
			want:   agyErr,
		},
		"unchanged frame is ignored": {
			frame:  "agy\n> build a todo app\n" + agyErr + "\n> \n",
			before: "agy\n> build a todo app\n" + agyErr + "\n> \n",
			sent:   "build a todo app",
			want:   "",
		},
		"short message does not match substring inside error": {
			frame:  "agy\n> in\n" + agyErr + "\n> \n",
			before: "agy\n> \n",
			sent:   "in",
			want:   agyErr,
		},
		"collapsed paste compares error counts": {
			frame:  "agy\n> [Pasted text #1 +5 lines]\n" + agyErr + "\n> [Pasted text #2 +5 lines]\n" + agyErr + "\n> \n",
			before: "agy\n> [Pasted text #1 +5 lines]\n" + agyErr + "\n> \n",
			sent:   "a very long pasted prompt that was collapsed",
			want:   agyErr,
		},
		"collapsed paste ignores stale error": {
			frame:  "agy\n> [Pasted text #1 +5 lines]\n" + agyErr + "\n> [Pasted text #2 +5 lines]\nDone.\n> \n",
			before: "agy\n> [Pasted text #1 +5 lines]\n" + agyErr + "\n> \n",
			sent:   "a very long pasted prompt that was collapsed",
			want:   "",
		},
		"briefing turn error with no sent text": {
			frame:  "agy\n" + agyErr + "\n> \n",
			before: "",
			sent:   "",
			want:   agyErr,
		},
		"old error above recovered turn is ignored without sent text": {
			frame:  "agy\n> netfail2\n" + agyErr + "\n> recover\ngot:recover\nok:recover\n> \n",
			before: "",
			sent:   "",
			want:   "",
		},
	} {
		if got := chatNetworkError(tc.frame, tc.before, tc.sent); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// fakeChatPane starts a provider-like CLI in its own tmux window and makes
// it the Marshal chat: it prints a "> " prompt, echoes each line it reads as
// "got:<line>", and for a line "slow" stays busy for a moment with an
// "esc to interrupt" status before its next prompt.
func fakeChatPane(t *testing.T, w *Workspace) string {
	t.Helper()
	script := `printf 'fake provider\n> '
while IFS= read -r l; do
  printf 'got:%s\n' "$l"
  case "$l" in slow*) printf 'Working (esc to interrupt)'; sleep 2; printf '\r\033[K';; esac
  printf '> '
done`
	var pane string
	if err := tmux.NewWindow(context.Background(), w.tmuxSession, "marshal-chat-fake", w.workDir, nil, []string{"sh", "-c", script}, &pane); err != nil {
		t.Fatal(err)
	}
	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: pane, window: "marshal-chat-fake", provider: "codex"}
	w.tmuxMu.Unlock()
	waitForTmuxOutput(t, pane, "fake provider")
	return pane
}

func echoState(w *Workspace, text string) string {
	for _, e := range w.sayEchoList() {
		if e.Text == text {
			return e.State
		}
	}
	return ""
}

// With no chat open nothing is sent and the text stays in the composer.
func TestBoardComposerWithoutChatKeepsTheText(t *testing.T) {
	w := emptyBoardWorkspace(t)
	ctx := context.Background()
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 's'})
	lines, _, _ := w.frameLinesFull(100, 30)
	if !strings.Contains(StripANSI(lines[len(lines)-1]), "to the Marshal ›") {
		t.Fatalf("s did not open the message line: %q", lines[len(lines)-1])
	}
	for _, r := range "build it" {
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: r})
	}
	if w.composer.Text() != "build it" {
		t.Fatalf("a Board key took a letter of the message: %q", w.composer.Text())
	}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter})
	if w.composer.Text() != "build it" {
		t.Fatalf("composer %q", w.composer.Text())
	}
	if echoState(w, "build it") != sayFailed {
		t.Fatalf("echo %+v", w.sayEchoList())
	}
	// v0.8.14: the answer says it was not sent, why, and that the text is back.
	if !strings.Contains(w.state.LastOutput, "Not sent: the Marshal chat is not running (no Marshal chat is open") || !strings.Contains(w.state.LastOutput, "Your text is back") {
		t.Fatalf("answer %q", w.state.LastOutput)
	}
	// Esc closes the message line; a command still runs as a command.
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEsc})
	if w.composing() {
		t.Fatal("Esc left the message line open")
	}
	for _, r := range "/help" {
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: r})
	}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter})
	if len(w.sayEchoList()) != 1 {
		t.Fatal("a command was said to the Marshal")
	}
}
