//go:build linux

package tui

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func enterInChat(t *testing.T, w *Workspace, text string) {
	t.Helper()
	w.focusNativeChat(true)
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: text})
	if !w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter}) {
		t.Fatalf("the chat did not take %q", text)
	}
}

// Every documented /marshal command typed in the chat runs as Marshal's own
// command, once and as typed, and the provider never sees it.
func TestEveryMarshalCommandTypedInTheChatIsMarshals(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	tr := withDrawnChat(t, w)
	w.uiEvents = make(chan func(), 1024)
	w.workers.stop() // the commands are recognised, not carried out
	var seen []string
	commandSeen = func(cmd string) { seen = append(seen, cmd) }
	defer func() { commandSeen = nil }()

	doc := regexp.MustCompile(`^  (/marshal\b.*?)(?:   *\S.*)?$`)
	optional := regexp.MustCompile(`\s*\[[^\]]*\]`)
	argument := regexp.MustCompile(`<[^>]*>`)
	n := 0
	for _, line := range strings.Split(marshalUsage+"\n"+manualUsage()+manualUsageExtras(), "\n") {
		m := doc.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		command := strings.TrimSpace(argument.ReplaceAllString(optional.ReplaceAllString(m[1], ""), "T01"))
		n++
		seen = nil
		enterInChat(t, w, command)
		if len(slices.Compact(seen)) != 1 || seen[0] != command {
			t.Errorf("%q ran %q", command, seen)
		}
	}
	if n < 20 {
		t.Fatalf("only %d documented commands found", n)
	}
	if got := tr.sentTurns(); len(got) != 0 {
		t.Fatalf("the provider was sent %q", got)
	}
}

// A path at the start of a sentence is no command: the sentence goes to the
// Marshal from the chat and from the Board. A mistyped command is named.
func TestTextThatStartsWithASlashReachesTheMarshal(t *testing.T) {
	const text = "/etc/hosts looks wrong, please check it"
	for name, enter := range map[string]func(*testing.T, *Workspace, string){
		"chat": enterInChat,
		"Board": func(t *testing.T, w *Workspace, text string) {
			w.runCommand(t.Context(), text)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, tr := boardWithNativeChat(t)
			enter(t, w, text)
			chatWaitFor(t, "the sentence", func() bool { return len(tr.sentTurns()) == 1 })
			if got := tr.sentTurns()[0]; got != text {
				t.Fatalf("sent %q", got)
			}
			enter(t, w, "/marhsal status")
			if out := quitOutput(w); !strings.Contains(out, "Unknown command") {
				t.Fatalf("answer %q", out)
			}
			if got := tr.sentTurns(); len(got) != 1 {
				t.Fatalf("a mistyped command was sent: %q", got)
			}
		})
	}
	for text, want := range map[string]bool{"/": false, "/marshal": false, "/marshal import a/b go test ./...": false, "/a/b": true, " /a/b c": true, "//": true} {
		if slashText(text) != want {
			t.Errorf("slashText(%q) = %v", text, !want)
		}
	}
}
