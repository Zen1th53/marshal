package tui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// ownChatWindow is a window with its host. opened gives the stand-in of every
// conversation that was started.
func ownChatWindow(t *testing.T) (w *Workspace, opened func() []*fakeChatTransport) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho 2.1.329\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, _ = realControlWorkspace(t, "SESSION-real-shape", false)
	var out bytes.Buffer
	w.terminal = &Terminal{isTerm: true, out: &out, inFd: -1, outFd: -1}
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	var mu sync.Mutex
	var all []*fakeChatTransport
	standInProvider(t, func(string) (chattransport.Transport, error) {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, newFakeChatTransport())
		return all[len(all)-1], nil
	})
	return w, func() []*fakeChatTransport {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(all)
	}
}

func windowText(w *Workspace) string {
	lines, _, _ := w.frameLines(140, 44)
	return StripANSI(strings.Join(lines, "\n"))
}

func clickWindow(t *testing.T, w *Workspace, text string) {
	t.Helper()
	for row, line := range strings.Split(windowText(w), "\n") {
		if at := strings.Index(line, text); at >= 0 {
			w.handleHandKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row + 1, MouseColumn: VisibleLen(line[:at]) + 1})
			return
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", text, windowText(w))
}

// The records have the shape that Codex gives them over its adapter: the command
// only as the detail of the call, and no words for a failure.
func TestCommandItsOutputIsShown(t *testing.T) {
	w, opened := ownChatWindow(t)
	if _, err := w.openProviderCommand(t.Context(), "claude", []string{"--", "run it"}); err != nil {
		t.Fatal(err)
	}
	fake := opened()[0]
	chatWaitFor(t, "the message", func() bool { return slices.Contains(fake.sentTurns(), "run it") })
	var printed strings.Builder
	for i := range 12 {
		fmt.Fprintf(&printed, "synthetic line %d.\n", i+1)
	}
	printed.WriteString("\n(exit code 2)")
	fake.events <- chattransport.Event{Kind: chattransport.EventToolUse, ToolID: "call", ToolName: "exec_command", EventRecord: chattransport.EventRecord{Detail: "ls /synthetic_missing"}}
	fake.events <- chattransport.Event{Kind: chattransport.EventToolResult, ToolID: "call", IsError: true, EventRecord: chattransport.EventRecord{Output: printed.String()}}
	chatWaitFor(t, "the end of the output", func() bool { return strings.Contains(windowText(w), "(exit code 2)") })
	shown := windowText(w)
	for _, want := range []string{"exec_command  ls /synthetic_missing", "failed", "synthetic line 12.", "earlier lines"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the screen lacks %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "synthetic line 1.") {
		t.Errorf("the whole output is there without a click:\n%s", shown)
	}
	clickWindow(t, w, "exec_command")
	if shown := windowText(w); !strings.Contains(shown, "synthetic line 1.") {
		t.Errorf("a click does not show the whole output:\n%s", shown)
	}
	clickWindow(t, w, "synthetic line 1.")
	if shown := windowText(w); strings.Contains(shown, "synthetic line 1.") {
		t.Errorf("the second click does not close it:\n%s", shown)
	}
}

// A turn that ended in the middle has two records: its end, and a result without
// words. One line says why, and none calls it an error.
func TestStoppedAnswerSaysSo(t *testing.T) {
	warning := control.JournalRecord{Kind: "error", JournalNote: control.JournalNote{Note: "warning", Detail: "You refused this."}}
	for name, c := range map[string]struct {
		by     string
		before []control.JournalRecord
		want   string
	}{
		"the owner":      {"owner", nil, "Stopped by you."},
		"the provider":   {"", nil, "This answer ended before it was complete."},
		"a refused step": {"", []control.JournalRecord{warning}, "You refused this."},
	} {
		s, _ := clickSession(t)
		records := append([]control.JournalRecord{{Turn: "t", State: "queued", Text: "run it"}, {Turn: "t", State: "running"}, {Turn: "t", Kind: "text", Text: "I run it."}}, c.before...)
		for _, r := range append(records, control.JournalRecord{Turn: "t", State: "interrupted", CutBy: c.by, Text: "run it"}, control.JournalRecord{Turn: "t", Kind: "result", Failed: true}) {
			s.recordLocked(r)
		}
		var told []string
		for _, e := range s.view.Entries()[2:] {
			told = append(told, string(e.Role)+" "+e.Text)
		}
		if !slices.Equal(told, []string{"note " + c.want}) || s.view.Thinking() {
			t.Errorf("%s: the owner reads %q", name, told)
		}
	}
	s, _ := clickSession(t)
	s.recordLocked(control.JournalRecord{Turn: "t", Kind: "result", Failed: true})
	if e := s.view.Entries(); len(e) != 1 || strings.TrimSpace(e[0].Text) == "" {
		t.Errorf("a failure without words: %+v", e)
	}
}

// The word new opens another conversation. The other words come back to the one
// that is open.
func TestNewOpensANewConversation(t *testing.T) {
	w, _ := ownChatWindow(t)
	command := func(line string) string {
		t.Helper()
		if _, err := w.cmd.Handle(t.Context(), line); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		return w.handShown().id
	}
	first := command("/claude")
	if again := command("/claude open"); again != first {
		t.Error("/claude open left the open conversation")
	}
	second := command("/claude new")
	if second == first {
		t.Fatal("/claude new came back to the open conversation")
	}
	w.hideHandSession()
	if back := command("/claude"); back != second {
		t.Error("/claude did not come back to the newest conversation")
	}
	if third := command("/claude new"); third == second || third == first {
		t.Error("the second /claude new opened nothing new")
	}
}

// When no conversation runs, an empty one opens. It names the earlier one, and a
// click goes on with that.
func TestEmptyConversationNamesTheEarlierOne(t *testing.T) {
	w, opened := ownChatWindow(t)
	if _, err := w.openProviderCommand(t.Context(), "claude", []string{"--", "synthetic question"}); err != nil {
		t.Fatal(err)
	}
	fake := opened()[0]
	chatWaitFor(t, "the message", func() bool { return slices.Contains(fake.sentTurns(), "synthetic question") })
	fake.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "synthetic-session"}
	fake.events <- chattransport.Event{Kind: chattransport.EventText, Text: "synthetic answer"}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	chatWaitFor(t, "the answer", func() bool {
		return strings.Contains(windowText(w), "synthetic answer") && !strings.Contains(windowText(w), "thinking")
	})
	first := w.handShown().id
	if _, err := w.sessionOperation(t.Context(), first, control.EndSession{}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.openProviderCommand(t.Context(), "claude", nil); err != nil {
		t.Fatal(err)
	}
	if w.handShown().id == first || !strings.Contains(windowText(w), "go on with your earlier one") {
		t.Fatalf("the earlier conversation is not named:\n%s", windowText(w))
	}
	// The empty one is no earlier conversation when it has ended too.
	if _, err := w.sessionOperation(t.Context(), w.handShown().id, control.EndSession{}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.openProviderCommand(t.Context(), "claude", nil); err != nil {
		t.Fatal(err)
	}
	if shown := windowText(w); !strings.Contains(shown, "go on with your earlier one: synthetic question") {
		t.Fatalf("after an empty conversation:\n%s", shown)
	}
	clickWindow(t, w, "go on with your earlier one")
	chatWaitFor(t, "the earlier conversation", func() bool {
		shown := windowText(w)
		return strings.Contains(shown, "synthetic answer") && !strings.Contains(shown, "go on with your earlier one")
	})
}

// Commands of Marshal that its list leaves out work inside the conversation too.
func TestSessionsCommandInsideAConversation(t *testing.T) {
	s, _ := clickSession(t)
	s.order(t.Context(), "/sessions")
	for _, e := range s.view.Entries() {
		t.Errorf("the conversation says %q", e.Text)
	}
	if s.w.handShown() != nil {
		t.Error("Marshal did not take the command")
	}
	s.w.hand.shown = true
	s.order(t.Context(), "/sesions")
	if entries := s.view.Entries(); len(entries) != 1 || !strings.Contains(entries[0].Text, "Did you mean /sessions?") {
		t.Errorf("a mistyped one: %+v", entries)
	}
}
