//go:build linux

package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// composerHost is a host whose provider offers what facts say.
type composerHost struct {
	*journalHost
	facts control.SessionFacts
	asked []control.SessionOperation
	sent  []control.ChatSend
	lose  int // how many answers to a message are lost
	tries map[string]int
}

func (h *composerHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.mu.Lock()
	switch c.Operation.(type) {
	case control.ReadJournal:
		h.mu.Unlock()
		return h.journalHost.SessionOperation(ctx, c)
	case control.ReadFacts:
	default:
		h.asked = append(h.asked, c.Operation)
	}
	defer h.mu.Unlock()
	reply := control.SessionReply{RequestID: c.RequestID, State: control.Completed}
	switch op := c.Operation.(type) {
	case control.ReadFacts:
	case control.ChooseModel:
		if op.Model == "slow" {
			return reply, fmt.Errorf("%w: the plan does not include slow", model.ErrConflict)
		}
		h.facts.Model.Current, h.facts.Model.ChosenBy = op.Model, control.ChosenByOwner
	case control.ChooseMode:
		h.facts.Mode.Current = op.Mode
	case control.FindFiles:
		reply.Files = &control.FileMatches{Files: []control.ProjectPath{"docs/a plan.md"}}
		return reply, nil
	case control.PutAttachment:
		reply.Attachment = &control.Attachment{ID: "pic-1"}
		return reply, nil
	}
	facts := h.facts
	reply.Facts = &facts
	return reply, nil
}

func (h *composerHost) Submit(_ context.Context, c control.Command) (control.Receipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if send, ok := c.Operation.(control.ChatSend); ok {
		if h.tries == nil {
			h.tries = map[string]int{}
		}
		if h.tries[c.RequestID]++; h.tries[c.RequestID] == 1 {
			h.sent = append(h.sent, send)
		}
		if h.lose > 0 {
			h.lose--
			return control.Receipt{}, errors.New("the answer was lost")
		}
	}
	return control.Receipt{State: control.Accepted}, nil
}

func (h *composerHost) operations() []control.SessionOperation {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked)
}

func offeredComposer(t *testing.T, facts control.SessionFacts) (*Workspace, *composerHost, *fakeChatTransport) {
	t.Helper()
	w, runtime, tr := boardWithNativeChat(t)
	_ = runtime
	h := &composerHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}, facts: facts}
	h.add(control.JournalRecord{Kind: "session"})
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{tr}
	w.chat.provider = "claude"
	w.chat.mu.Unlock()
	w.focusNativeChat(true)
	chatWaitFor(t, "the provider's facts", func() bool { return w.composerChat().facts != nil })
	return w, h, tr
}

func composerPress(t *testing.T, w *Workspace, events ...KeyEvent) {
	t.Helper()
	for _, event := range events {
		w.handleDockedChatKey(t.Context(), event)
	}
}

func composerType(t *testing.T, w *Workspace, text string) {
	t.Helper()
	for _, r := range text {
		composerPress(t, w, KeyEvent{Type: KeyRune, Rune: r})
	}
}

func composerText(w *Workspace) string {
	return StripANSI(strings.Join(w.composerRows(boardVisual{theme: NewTheme(ThemeNoColor, true, true)}, 110, 12), "\n"))
}

// A provider that offers everything: its lists open, and only Enter changes
// something.
func TestComposerOffersWhatTheProviderHas(t *testing.T) {
	yes := true
	w, h, tr := offeredComposer(t, control.SessionFacts{
		Provider: "claude", CLIVersion: "9.8.7", Connection: "ACP 0.119.2", Plan: "max",
		Commands: []control.ProviderCommand{{Name: "compact", Description: "shorten"}, {Name: "goal", Description: "its own goal"}},
		Model:    control.Choices{Current: "fast", Options: []control.Choice{{ID: "fast", Name: "Fast"}, {ID: "deep", Name: "Deep"}, {ID: "slow", Name: "Slow"}}},
		Level:    control.Choices{Current: "low", Options: []control.Choice{{ID: "low"}, {ID: "high"}}},
		Mode:     control.Choices{Current: "ask", Options: []control.Choice{{ID: "ask"}, {ID: "free", Forbidden: "Marshal decides permissions"}, {ID: "plan"}}},
		Can:      control.Abilities{Stop: &yes, Pictures: &yes},
		Turn:     &control.TurnFacts{ID: "t1", State: "running"},
	})
	if got := composerText(w); !strings.Contains(got, "9.8.7") || !strings.Contains(got, "ACP 0.119.2") || !strings.Contains(got, "Fast") || !strings.Contains(got, "context ?") {
		t.Errorf("the facts line is\n%s", got)
	}

	// Both have /goal: the bare name is Marshal's.
	composerType(t, w, "/goal")
	if got := composerText(w); !strings.Contains(got, "/claude:goal") || !strings.Contains(got, "Marshal") {
		t.Errorf("the commands are\n%s", got)
	}
	c := w.composerChat()
	if _, _, theirs := w.providerCommand(c, "/goal x"); theirs {
		t.Error("/goal went to the provider")
	}
	if op, listed, _ := w.providerCommand(c, "/claude:goal x y"); !listed || op.Command != "goal" || op.Arguments != "x y" {
		t.Errorf("/claude:goal is %+v, listed %t", op, listed)
	}
	composerPress(t, w, KeyEvent{Type: KeyEsc})
	if text, _, _ := w.composerDraft(); text != "/goal" || len(h.operations()) != 0 {
		t.Errorf("Esc left %q and sent %v", text, h.operations())
	}
	w.chat.mu.Lock()
	w.chat.view.Clear()
	w.chat.mu.Unlock()

	// No picker changes anything without Enter.
	for _, open := range []KeyType{KeyAltP, KeyShiftTab, KeyAltM} {
		composerPress(t, w, KeyEvent{Type: open}, KeyEvent{Type: KeyDown})
		if got := composerText(w); !strings.Contains(got, "Esc changes nothing") {
			t.Errorf("key %v opened\n%s", open, got)
		}
		composerPress(t, w, KeyEvent{Type: KeyEsc})
	}
	if got := h.operations(); len(got) != 0 {
		t.Fatalf("looking at the lists sent %v", got)
	}
	composerPress(t, w, KeyEvent{Type: KeyAltP}, KeyEvent{Type: KeyDown}, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the chosen model", func() bool {
		return strings.Contains(composerText(w), "Deep") && !strings.Contains(composerText(w), "Setting")
	})
	// A refusal leaves what was in use.
	composerPress(t, w, KeyEvent{Type: KeyAltP}, KeyEvent{Type: KeyDown}, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the refusal", func() bool { return strings.Contains(composerChatText(w), "the plan does not include slow") })
	if got := composerText(w); !strings.Contains(got, "Deep") {
		t.Errorf("after a refusal the line is\n%s", got)
	}
	// The mode's key passes the forbidden one.
	composerPress(t, w, KeyEvent{Type: KeyAltM}, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the chosen mode", func() bool {
		return slices.Contains(h.operations(), control.SessionOperation(control.ChooseMode{Mode: "plan"}))
	})

	composerType(t, w, "see @pl")
	chatWaitFor(t, "the files", func() bool { return strings.Contains(composerText(w), "docs/a plan.md") })
	composerPress(t, w, KeyEvent{Type: KeyTab})
	picture := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(picture, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	composerPress(t, w, KeyEvent{Type: KeyPaste, Paste: picture})
	chatWaitFor(t, "the picture", func() bool { return strings.Contains(composerText(w), "a.png (1 KB)") })
	composerPress(t, w, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the message", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.sent) == 1 })
	if got := h.sent[0]; got.Text != `see @"docs/a plan.md"` || got.Attachments != "pic-1" || len(tr.sentTurns()) != 0 {
		t.Errorf("sent %+v and %v", got, tr.sentTurns())
	}
	// An earlier input comes back with Up, and Esc stops the turn once.
	composerPress(t, w, KeyEvent{Type: KeyUp})
	if text, _, _ := w.composerDraft(); text != `see @"docs/a plan.md"` {
		t.Errorf("Up shows %q", text)
	}
	composerPress(t, w, KeyEvent{Type: KeyEsc})
	chatWaitFor(t, "the stop", func() bool {
		return slices.Contains(h.operations(), control.SessionOperation(control.StopTurn{Turn: "t1"}))
	})
}

func composerChatText(w *Workspace) string {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	var b strings.Builder
	for _, e := range w.chat.view.Entries() {
		b.WriteString(e.Text + "\n")
	}
	return b.String()
}

// A provider that offers nothing: each key answers with one honest line, and
// nothing is sent. What was never reported is not called missing.
func TestComposerSaysWhatTheProviderLacks(t *testing.T) {
	no := false
	none := control.Choices{Options: []control.Choice{}}
	for _, test := range []struct {
		name  string
		facts control.SessionFacts
		want  string
	}{
		{"off", control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7", Commands: []control.ProviderCommand{}, Model: none, Level: none, Mode: none,
			Can: control.Abilities{Stop: &no, Pictures: &no}, Turn: &control.TurnFacts{ID: "t1", State: "running"}}, "does not offer a choice of "},
		{"unknown", control.SessionFacts{Provider: "claude", Can: control.Abilities{Stop: &no, Pictures: &no}}, "Not known yet: "},
	} {
		t.Run(test.name, func(t *testing.T) {
			w, h, _ := offeredComposer(t, test.facts)
			for _, key := range []struct {
				open KeyType
				what string
			}{{KeyAltP, "models"}, {KeyShiftTab, "thinking levels"}, {KeyAltM, "modes"}} {
				before := composerChatText(w)
				composerPress(t, w, KeyEvent{Type: key.open})
				if got := strings.TrimPrefix(composerChatText(w), before); !strings.Contains(got, test.want) || !strings.Contains(got, key.what) || strings.Count(got, "\n") != 1 {
					t.Errorf("the line about %s is %q", key.what, got)
				}
			}
			picture := filepath.Join(t.TempDir(), "a.png")
			if err := os.WriteFile(picture, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			composerPress(t, w, KeyEvent{Type: KeyPaste, Paste: picture})
			if text, _, _ := w.composerDraft(); text != picture {
				t.Errorf("the pasted path became %q", text)
			}
			composerPress(t, w, KeyEvent{Type: KeyEsc})
			if got := h.operations(); len(got) != 0 {
				t.Errorf("sent %v", got)
			}
			if test.name == "off" && !strings.Contains(composerChatText(w), "does not offer to stop a turn") {
				t.Errorf("Esc says nothing:\n%s", composerChatText(w))
			}
		})
	}
}

// In a narrow terminal whole parts leave the line, the least needed first.
func TestFactsLineInANarrowTerminal(t *testing.T) {
	parts := []console.FactsPart{{Text: "Claude"}, {Text: "Deep", Drop: 2}, {Text: "project", Drop: 8}, {Text: "context 40%", Drop: 1}}
	for cols, want := range map[int]string{60: "Claude · Deep · project · context 40%", 28: "Claude · Deep · context 40%", 22: "Claude · context 40%", 8: "Claude"} {
		if got := (console.ThreadView{Cols: cols}).FactsLine(parts); got != want {
			t.Errorf("%d cells show %q, want %q", cols, got, want)
		}
	}
}

// A message with a picture whose answers are lost is not sent a second time, and
// is not called "not sent".
func TestPictureMessageWithLostAnswers(t *testing.T) {
	w, h, _ := offeredComposer(t, control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7"})
	composerText(w) // the input learns which conversation is open
	send := func(lose int) {
		t.Helper()
		h.mu.Lock()
		h.lose = lose
		h.mu.Unlock()
		w.chatLine.mu.Lock()
		w.chatLine.pictures = []composerPicture{{id: "pic-1", name: "a.png"}}
		w.chatLine.mu.Unlock()
		composerType(t, w, "look")
		composerPress(t, w, KeyEvent{Type: KeyEnter})
	}
	send(1)
	chatWaitFor(t, "the second try", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return slices.Contains(slices.Collect(maps.Values(h.tries)), 2)
	})
	send(composerTries)
	chatWaitFor(t, "the note", func() bool { return strings.Contains(composerChatText(w), "It is not known whether your message") })
	h.mu.Lock()
	defer h.mu.Unlock()
	if text, _, _ := w.composerDraft(); text != "" || len(h.sent) != 2 || len(h.tries) != 2 || strings.Contains(composerChatText(w), "Not sent") {
		t.Errorf("draft %q, sent %d, tries %v", text, len(h.sent), h.tries)
	}
}

// Every command that Marshal carries out is Marshal's in the input too.
func TestMarshalOwnsItsCommands(t *testing.T) {
	source, err := os.ReadFile("commands.go")
	if err != nil {
		t.Fatal(err)
	}
	w, _, _ := boardWithNativeChat(t)
	n := 0
	for _, line := range regexp.MustCompile(`(?m)^\tcase ("/.*):$`).FindAllStringSubmatch(string(source), -1) {
		for _, name := range regexp.MustCompile(`"(/[^" ]+)"`).FindAllStringSubmatch(line[1], -1) {
			if n++; !w.marshalOwns(name[1]) {
				t.Errorf("%s would go to the provider", name[1])
			}
		}
	}
	if n < 50 {
		t.Fatalf("only %d commands were found", n)
	}
}

// Enter never puts a command that only resembles the typed one in its place: the
// next Enter would run it.
func TestComposerEnterRunsNoOtherCommand(t *testing.T) {
	w, h, tr := offeredComposer(t, control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7",
		Commands: []control.ProviderCommand{{Name: "openai-templates:artifact-template-three-statement-forecast"}, {Name: "compact"}}})
	composerType(t, w, "/theme")
	if got := composerText(w); !strings.Contains(got, "/openai-templates:") {
		t.Fatalf("the menu offers no loose match:\n%s", got)
	}
	composerPress(t, w, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "one question to the host", func() bool { return len(h.operations()) == 1 })
	if op, ok := h.operations()[0].(control.RunProviderCommand); !ok || op.Command != "theme" || len(tr.sentTurns()) != 0 {
		t.Errorf("Enter asked for %+v and sent %v", h.operations(), tr.sentTurns())
	}
	names := append(w.composerCommands(w.composerChat()), "/mode", "/model")
	for typed, want := range map[string]string{"statsu": "/status", "compcat": "/compact", "modle": "/model", "theme": ""} {
		if got := nearestCommand(typed, names); got != want {
			t.Errorf("/%s is near %q, want %q", typed, got, want)
		}
	}
}
