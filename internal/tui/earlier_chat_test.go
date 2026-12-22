package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// storedChatOf108 writes the record of the Marshal's chat as 1.0.8 wrote it.
func storedChatOf108(t *testing.T, w *Workspace) string {
	t.Helper()
	root := w.providerRoot()
	path := statepath.Path(root, "tmux-chat.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := `{"state_namespace":".marshal","history_baseline":[],"provider":"codex","binary":"codex","args":["-c","developer_instructions=MARSHAL PROTOCOL — MANUAL WORK MODE\\nThe rules of 1.0.8.\\n"],"env":null,"session_id":"old-conversation","run_id":"RUN-1","confinement":"MODE","sessions":{"codex":{"session_id":"old-conversation","confinement":"MODE"}}}`
	// A conversation never goes on with the rights of the other work mode.
	data = strings.ReplaceAll(data, "MODE", string(chatLaunchConfinement(w.marshalChatPolicy(t.Context()), "codex", nil)))
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// The conversation of 1.0.8 goes on, or its name is kept and the owner is told.
func TestChatOfAnEarlierVersion(t *testing.T) {
	open := func(t *testing.T, w *Workspace, root string) chatBinding {
		t.Helper()
		if _, err := w.launchNativeChat(context.Background(), "codex", root, "codex", marshalChatArgs(t, w, "codex"), nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		return loadChatBinding(root)
	}
	t.Run("goes on", func(t *testing.T) {
		w, _ := realControlWorkspace(t, "SESSION-earlier", false)
		w.screen = NewScreen(nil)
		started := drawnChats(t, w)
		root := storedChatOf108(t, w)
		saved := open(t, w, root)
		if got := started(); len(got) != 1 || got[0].SessionID() != "old-conversation" {
			for _, tr := range got {
				t.Logf("started with %q", tr.SessionID())
			}
			policy := w.marshalChatPolicy(t.Context())
			t.Fatalf("the earlier conversation was not continued: %d started, Manual free %v, saved %q, earlier %+v", len(got), policy.ManualFree, saved.SessionID, saved.Earlier)
		}
		if note := w.earlierChatNote(saved.Conversation); !strings.Contains(note, "goes on here") {
			t.Fatalf("the owner is told %q", note)
		}
	})
	t.Run("a new one keeps its name", func(t *testing.T) {
		w, _ := realControlWorkspace(t, "SESSION-earlier-new", false)
		w.screen = NewScreen(nil)
		started := drawnChats(t, w)
		root := storedChatOf108(t, w)
		if err := forgetChatConversation(root); err != nil {
			t.Fatal(err)
		}
		saved := open(t, w, root)
		if got := started(); len(got) != 1 || got[0].SessionID() == "old-conversation" {
			t.Fatal("a new conversation was asked for")
		}
		if note := w.earlierChatNote(saved.Conversation); !strings.Contains(note, "/sessions earlier") {
			t.Fatalf("the owner is told %q", note)
		}
		kept, ok := w.keptConversation(root, w.earlierChatID(root, *saved.Earlier))
		if !ok || kept.ProviderSession != "old-conversation" {
			t.Fatalf("the kept conversation is %+v", kept)
		}
	})
}

// Other rules are no reason to drop a Codex conversation in Manual; a launch
// without any is (TestManualCodexRestartReissuesPlannerBriefing).
func TestCodexChatOfAnEarlierVersionInManual(t *testing.T) {
	old := chatBinding{Provider: "codex", SessionID: "old", Confinement: chatFree,
		Args: []string{"-c", "developer_instructions=MARSHAL PROTOCOL — MANUAL WORK MODE\nThe rules of 1.0.8.\n"}}
	policy := marshalChatPolicy{ManualFree: true}
	if id, _ := old.sessionFor("codex", policy); id != "old" {
		t.Fatalf("resumes %q", id)
	}
	old.Conversation = "chat-1"
	if id, _ := old.sessionFor("codex", policy); id != "" {
		t.Fatalf("a conversation of this version with other rules resumes %q", id)
	}
}

// The reason of a refusal reaches the owner, not only the log.
func TestKeptChatRefusalIsShown(t *testing.T) {
	why := "an earlier version's Claude chat may still be open in its own window (process 763). Close it, type /view chat closed, then /sessions earlier again."
	if got := plainCommandError("/sessions earlier", keptChatRefused(errors.New("unavailable: "+why))); got != "A"+why[1:] {
		t.Fatalf("the owner reads %q", got)
	}
}
