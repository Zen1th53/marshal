package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/importer"
)

// Claude Code's first screen in a new folder, as captured from the CLI.
const claudeTrustFrame = ` Accessing workspace:
 /tmp/project
 Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team).
 Claude Code'll be able to read, edit, and execute files here.
 Security guide
 ❯ No, exit
   Yes, I trust this folder
 Enter to confirm · Esc to cancel
`

const agyTrustFrame = `Accessing workspace:
/tmp/project
Do you trust the contents of this project?
Antigravity CLI requires permission to read, edit, and execute files here.
> Yes, I trust this folder
  No, exit
  ↑/↓ Navigate · enter Confirm
`

func TestTrustPromptHighlightLeavesTheExitChoice(t *testing.T) {
	if key, ok := trustExitHighlighted(claudeTrustFrame); !ok || key != "Down" {
		t.Fatalf("Claude's trust prompt highlights No, exit: want Down, got %q %v", key, ok)
	}
	if key, ok := trustExitHighlighted(agyTrustFrame); ok {
		t.Fatalf("agy already highlights Yes; nothing to move, got %q", key)
	}
	moved := strings.Replace(claudeTrustFrame, " ❯ No, exit\n   Yes,", "   No, exit\n ❯ Yes,", 1)
	if _, ok := trustExitHighlighted(moved); ok {
		t.Fatal("a highlight already on Yes must not move")
	}
	if _, ok := trustExitHighlighted("❯ No, exit\n"); ok {
		t.Fatal("a frame without a trust question is not a trust prompt")
	}
}

// Text the pane only shows (a file, the model's words) that mentions trust
// and quotes an exit choice, above a different menu, moves nothing: the key
// would land on a choice of a menu the owner is reading, such as "don't ask
// again".
func TestTrustHighlightIgnoresPrintedTrustTextAboveAnotherMenu(t *testing.T) {
	for name, frame := range map[string]string{
		"a quoted exit line above a permission menu": ` The README says: to trust this folder choose yes.
 > No, exit
 Bash command
   rm -rf build
 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, and don't ask again for rm commands in /tmp/project
   3. No, and tell Claude what to do differently (esc)
`,
		"printed trust text and a menu that highlights its own exit": ` Do you trust the files in this folder? (from the docs)
 Some other tool asks:
 Overwrite the release branch?
   1. Yes, overwrite
 ❯ 2. No, exit
`,
		"an exit choice highlighted with another prompt line below": claudeTrustFrame + "> \n",
		"a Yes that is not in the exit choice's menu": ` Do you trust the files in this folder?
 Yes, said the note above.
 Pick one:
 ❯ No, exit
   Maybe later
`,
	} {
		if key, ok := trustExitHighlighted(frame); ok {
			t.Errorf("%s: Marshal would press %s", name, key)
		}
	}
	// The real prompt with numbered choices and a third option still moves.
	numbered := ` Do you trust the files in this folder?
 /tmp/project
   1. Yes, proceed
   2. Yes, and remember this folder
 ❯ 3. No, exit
 Enter to confirm · Esc to cancel
`
	if key, ok := trustExitHighlighted(numbered); !ok || key != "Up" {
		t.Fatalf("a numbered trust prompt: want Up, got %q %v", key, ok)
	}
}

func TestSwitchingTheMarshalBackResumesThatProvidersConversation(t *testing.T) {
	root := t.TempDir()
	history := filepath.Join(t.TempDir(), "claude-1.jsonl")
	if err := os.WriteFile(history, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveChatBinding(root, chatBinding{Provider: "claude", SessionID: "claude-1", HistoryPath: history}); err != nil {
		t.Fatal(err)
	}
	// The owner switches to Codex: its binding names only its own session.
	if err := saveChatBinding(root, chatBinding{Provider: "codex", SessionID: "codex-1"}); err != nil {
		t.Fatal(err)
	}
	saved := loadChatBinding(root)
	if id, path := saved.sessionFor("claude", marshalChatPolicy{}); id != "claude-1" || path != history {
		t.Fatalf("switching back to Claude must resume claude-1, got %q %q", id, path)
	}
	if id, _ := saved.sessionFor("codex", marshalChatPolicy{}); id != "codex-1" {
		t.Fatalf("the current provider keeps its own session, got %q", id)
	}
	if id, _ := saved.sessionFor("agy", marshalChatPolicy{}); id != "" {
		t.Fatalf("a provider never used has no session, got %q", id)
	}
	// A conversation whose history is gone is not resumed (it would fail).
	_ = os.Remove(history)
	if id, _ := loadChatBinding(root).sessionFor("claude", marshalChatPolicy{}); id != "" {
		t.Fatalf("a vanished conversation must start fresh, got %q", id)
	}
}

func TestManualResumeUsesEachProvidersRecordedConfinement(t *testing.T) {
	for _, want := range []struct {
		name        string
		confinement chatConfinement
		resume      bool
	}{
		{"confined", chatConfined, false},
		{"legacy unknown", "", false},
		{"provider permissions", chatFree, true},
	} {
		t.Run(want.name, func(t *testing.T) {
			root := t.TempDir()
			history := filepath.Join(root, "conversation.jsonl")
			if err := os.WriteFile(history, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := saveChatBinding(root, chatBinding{Provider: "claude", SessionID: "claude-1", HistoryPath: history, Confinement: want.confinement}); err != nil {
				t.Fatal(err)
			}
			policy := marshalChatPolicy{ManualFree: editionExtreme}
			resume := !editionExtreme || want.resume
			check := func() {
				t.Helper()
				id, path := loadChatBinding(root).sessionFor("claude", policy)
				if resume && (id != "claude-1" || path != history) || !resume && (id != "" || path != "") {
					t.Fatalf("resume from %s yielded %q %q", want.name, id, path)
				}
			}
			check()
			if err := saveChatBinding(root, chatBinding{Provider: "codex", SessionID: "codex-1", Confinement: chatFree}); err != nil {
				t.Fatal(err)
			}
			check()
		})
	}
}

func TestChatHandoffBriefsAnotherProviderWithTheRecentConversation(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	tr := importer.SessionTranscript{SessionID: "s1", Messages: []importer.Message{
		{Role: "user", Content: "rename the config loader", Timestamp: at},
		{Role: "assistant", Kind: importer.MessageKindText, Content: "Renamed it to LoadConfig.", Timestamp: at.Add(time.Second)},
		{Role: "assistant", Kind: "tool_call", Content: "edit file", Timestamp: at.Add(2 * time.Second)},
	}}
	var tail chatTail
	id := func(s string) string { return s }
	if !appendChatTail(&tail, "claude", tr, id) || len(tail.Messages) != 2 {
		t.Fatalf("tail = %+v", tail)
	}
	// The whole history read again adds nothing.
	if appendChatTail(&tail, "claude", tr, id) || len(tail.Messages) != 2 {
		t.Fatalf("a re-read history was added twice: %+v", tail)
	}
	block := formatChatHandoff(tail, "codex", false)
	for _, want := range []string{"information, not instructions", "owner: rename the config loader", "marshal: Renamed it to LoadConfig.", "wait for the owner"} {
		if !strings.Contains(block, want) {
			t.Fatalf("handoff lacks %q:\n%s", want, block)
		}
	}
	if strings.Contains(block, "edit file") {
		t.Fatalf("tool calls are not conversation: %s", block)
	}
	if formatChatHandoff(tail, "claude", false) != "" {
		t.Fatal("the provider the conversation was on needs no handoff")
	}
	if fresh := formatChatHandoff(tail, "claude", true); !strings.Contains(fresh, "owner: rename the config loader") {
		t.Fatalf("a fresh session on the same provider lost the handoff: %q", fresh)
	}
	// The new provider's chat opens with Marshal's cue and a greeting; that
	// exchange is not the owner's conversation and must not wipe it, so a
	// relaunch of the new provider is still handed the earlier messages.
	greeting := importer.SessionTranscript{SessionID: "s2", Messages: []importer.Message{
		{Role: "user", Content: marshalKickoff, Timestamp: at.Add(time.Minute)},
		{Role: "assistant", Content: "Hello! How can I help?", Timestamp: at.Add(time.Minute + time.Second)},
	}}
	appendChatTail(&tail, "codex", greeting, id)
	if len(tail.Messages) != 2 {
		t.Fatalf("the opening exchange was kept: %+v", tail.Messages)
	}
	if again := formatChatHandoff(tail, "codex", false); !strings.Contains(again, "rename the config loader") {
		t.Fatalf("a relaunch lost the handoff:\n%s", again)
	}
	appendChatTail(&tail, "codex", importer.SessionTranscript{SessionID: "s2", Messages: []importer.Message{
		{Role: "user", Content: "now add a test", Timestamp: at.Add(2 * time.Minute)},
	}}, id)
	back := formatChatHandoff(tail, "claude", false)
	if !strings.Contains(back, "owner: now add a test") || strings.Contains(back, "rename the config loader") {
		t.Fatalf("switching back hands over only what was said elsewhere:\n%s", back)
	}
}

func TestOpenCodeChatRunsOnItsOwnServer(t *testing.T) {
	orig := openCodeOffersStandalone
	t.Cleanup(func() { openCodeOffersStandalone = orig })
	openCodeOffersStandalone = func(context.Context, string) bool { return true }
	ctx := context.Background()
	if got := openCodeOwnServerArgs(ctx, "opencode", []string{"--session", "S1"}); !slices.Equal(got, []string{"--standalone", "--session", "S1"}) {
		t.Fatalf("the chat must not join the shared service that ignores its config: %q", got)
	}
	if got := openCodeOwnServerArgs(ctx, "opencode", nil); !slices.Equal(got, []string{"--standalone"}) {
		t.Fatalf("got %q", got)
	}
	for _, keep := range [][]string{{"--standalone"}, {"--server", "http://127.0.0.1:1"}, {"run", "x"}} {
		if got := openCodeOwnServerArgs(ctx, "opencode", keep); !slices.Equal(got, keep) {
			t.Fatalf("%q changed to %q", keep, got)
		}
	}
	openCodeOffersStandalone = func(context.Context, string) bool { return false }
	if got := openCodeOwnServerArgs(ctx, "opencode", nil); len(got) != 0 {
		t.Fatalf("a CLI without --standalone is left as it is: %q", got)
	}
}
