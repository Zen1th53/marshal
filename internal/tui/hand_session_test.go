package tui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The owner's own conversation: opened with one more folder, written to, asked
// about, left while it runs and shown again.
func TestOwnConversationIsDrawnByMarshal(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho 2.1.329\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, _ := realControlWorkspace(t, "SESSION-own-conversation", false)
	var out bytes.Buffer
	w.terminal = &Terminal{isTerm: true, out: &out, inFd: -1, outFd: -1}
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := newFakeChatTransport()
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })

	if _, err := w.openProviderCommand(t.Context(), "claude", []string{"--add-dir", "no-such-folder"}); err == nil || fake.started {
		t.Fatalf("a folder that is not there: %v", err)
	}
	folder := t.TempDir()
	if _, err := w.openProviderCommand(t.Context(), "claude", []string{"--add-dir", folder, "--", "hello there"}); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "the first message", func() bool { return slices.Contains(fake.sentTurns(), "hello there") })
	fake.mu.Lock()
	args := slices.Clone(fake.session.Args)
	fake.mu.Unlock()
	if at := slices.Index(args, "--add-dir"); at < 0 || args[at+1] != folder {
		t.Fatalf("started with %q", args)
	}
	drawn := func(text string) func() bool {
		return func() bool {
			lines, _, _ := w.frameLines(100, 30)
			return strings.Contains(StripANSI(strings.Join(lines, "\n")), text)
		}
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventText, Text: "good day"}
	chatWaitFor(t, "the answer", drawn("good day"))

	fake.perms <- chattransport.PermissionAsk{ID: "ask", Provider: "claude", ToolName: "Bash", Input: json.RawMessage(`{"command":"make"}`), Summary: "make"}
	chatWaitFor(t, "the card", drawn("wants to use Bash"))
	chatWaitFor(t, "the owner's yes", func() bool {
		w.handleHandKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'y'})
		d, ok := fake.decision("ask")
		return ok && d.Allow
	})
	fake.events <- chattransport.Event{Kind: chattransport.EventResult}

	// The copy goes to the terminal and to no program of this computer.
	w.handleHandKey(t.Context(), KeyEvent{Type: KeyCtrlU})
	out.Reset()
	w.handleHandKey(t.Context(), KeyEvent{Type: KeyCtrlY})
	if want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("good day")) + "\x07"; out.String() != want {
		t.Fatalf("the terminal got %q", out.String())
	}

	w.handleHandKey(t.Context(), KeyEvent{Type: KeyF11})
	if w.handShown() != nil || !slices.Contains(w.openProviderSessions(), "Claude Code") {
		t.Fatalf("after F11: shown=%v open=%q", w.handShown() != nil, w.openProviderSessions())
	}
	first := w.hand.open.id
	if _, err := w.openProviderCommand(t.Context(), "claude", nil); err != nil {
		t.Fatal(err)
	}
	if s := w.handShown(); s == nil || s.id != first {
		t.Fatal("/claude did not come back to the open conversation")
	}
}

func TestProviderWordsBecomeAConversation(t *testing.T) {
	for _, c := range []struct {
		provider, args string
		want           handOpen
		resume, other  string
		last           bool
	}{
		{"claude", "--resume abc --fork-session", handOpen{copy: true}, "abc", "", false},
		{"claude", "--continue", handOpen{}, "", "", true},
		{"codex", "resume abc --add-dir /x", handOpen{folders: []string{"/x"}}, "abc", "", false},
		{"codex", "resume --last", handOpen{}, "", "", true},
		{"codex", "--sandbox read-only --search", handOpen{settings: []string{"sandbox=read-only", "search=on"}}, "", "", false},
		{"codex", "--sandbox danger-full-access", handOpen{}, "", "--sandbox", false},
		{"opencode", "run do it", handOpen{text: "do it"}, "", "", false},
		{"opencode", "--session s -m p/m", handOpen{model: "p/m"}, "s", "", false},
		{"agy", "--prompt-interactive hi --model=x", handOpen{text: "hi", model: "x"}, "", "", false},
		{"claude", "-- --not an option", handOpen{text: "--not an option"}, "", "", false},
	} {
		got, resume, last, other := providerOpening(c.provider, strings.Fields(c.args))
		if got.text != c.want.text || got.model != c.want.model || got.copy != c.want.copy || !slices.Equal(got.folders, c.want.folders) || resume != c.resume || last != c.last || other != c.other {
			t.Errorf("%s %s: %+v %q %v %q", c.provider, c.args, got, resume, last, other)
		}
	}
}
