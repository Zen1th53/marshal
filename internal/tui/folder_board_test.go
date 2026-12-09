package tui

import (
	"strings"
	"testing"
)

// The folder Board opens with its notice, answers every entry point with a
// plain sentence and quits only on q with an empty chat (or Esc).
func TestFolderBoardAnswersWithoutAProject(t *testing.T) {
	b := &FolderBoard{Notice: NonGitFolderNotice}
	painted := strings.Join(b.Lines(200), "\n")
	for _, want := range []string{"Marshal Board", "Now", NonGitFolderNotice, "[q] Quit"} {
		if !strings.Contains(painted, want) {
			t.Fatalf("Board lacks %q:\n%s", want, painted)
		}
	}
	for line, want := range map[string]string{
		"add a login page":       "need a Git project",
		"/marshal architecture":  "architecture needs a Git project",
		"/marshal status":        "command needs a Git project",
		"/marshal goal ship it":  "command needs a Git project",
		"hello, what can you do": "git init",
	} {
		if got := b.Submit(line); !strings.Contains(got, want) {
			t.Fatalf("%q answered %q", line, got)
		}
	}
	for _, r := range "aquit" {
		if b.key(KeyEvent{Type: KeyRune, Rune: r}) {
			t.Fatal("a typed q closed the Board")
		}
	}
	if b.key(KeyEvent{Type: KeyEnter}) || len(b.input) != 0 {
		t.Fatal("Enter did not send the chat")
	}
	if !strings.Contains(strings.Join(b.Lines(80), "\n"), "> aquit") {
		t.Fatal("the sent line is not in Activity")
	}
	if !b.key(KeyEvent{Type: KeyRune, Rune: 'q'}) || !b.key(KeyEvent{Type: KeyEsc}) {
		t.Fatal("q on an empty chat or Esc did not quit")
	}
}
