//go:build linux

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
)

// choiceHost keeps every request for one operation and answers it as told.
type choiceHost struct {
	*composerHost
	answer func(control.SessionCommand) (control.SessionReply, error, bool) // false leaves it to composerHost

	mu   sync.Mutex
	seen []control.SessionCommand
}

func (h *choiceHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	switch c.Operation.(type) {
	case control.ReadFacts, control.ReadJournal:
		return h.composerHost.SessionOperation(ctx, c)
	}
	h.mu.Lock()
	h.seen = append(h.seen, c)
	h.mu.Unlock()
	if h.answer != nil {
		if reply, err, own := h.answer(c); own {
			return reply, err
		}
	}
	return h.composerHost.SessionOperation(ctx, c)
}

func (h *choiceHost) commands() []control.SessionCommand {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.seen)
}

func choosingComposer(t *testing.T) (*Workspace, *choiceHost) {
	t.Helper()
	yes := true
	w, inner, _ := offeredComposer(t, control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7",
		Model: control.Choices{Current: "fast", Options: []control.Choice{{ID: "fast", Name: "Fast"}, {ID: "deep", Name: "Deep"}}},
		Level: control.Choices{Current: "low", Options: []control.Choice{{ID: "low"}, {ID: "high"}}},
		Mode:  control.Choices{Current: "ask", Options: []control.Choice{{ID: "ask"}, {ID: "plan"}}},
		Can:   control.Abilities{Pictures: &yes}})
	h := &choiceHost{composerHost: inner}
	w.executionClient = h
	composerText(w)
	return w, h
}

// When every answer to a choice is lost, it was asked for under one ID, and the
// owner reads that the outcome is not known, never that it was done.
func TestChoiceWithLostAnswers(t *testing.T) {
	for _, tc := range []struct {
		what string
		keys []KeyType // the keys of a level and a mode stand on the next one at once
	}{{"the model", []KeyType{KeyAltP, KeyDown, KeyEnter}}, {"the thinking level", []KeyType{KeyShiftTab, KeyEnter}}, {"the mode", []KeyType{KeyAltM, KeyEnter}}} {
		t.Run(tc.what, func(t *testing.T) {
			w, h := choosingComposer(t)
			h.answer = func(control.SessionCommand) (control.SessionReply, error, bool) {
				return control.SessionReply{}, errors.New("connection reset"), true
			}
			for _, key := range tc.keys {
				composerPress(t, w, KeyEvent{Type: key})
			}
			if row := composerText(w); !strings.Contains(row, "Setting ") && len(h.commands()) == 0 {
				t.Fatalf("the choice was not taken: facts %+v\n%s\n%s", w.composerChat().facts, composerChatText(w), row)
			}
			// Three tries with a pause between them: a busy machine takes a while.
			for end := time.Now().Add(30 * time.Second); !strings.Contains(composerChatText(w), "It is not known whether "+tc.what+" changed"); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("no answer:\n%s", composerChatText(w))
				}
			}
			seen := h.commands()
			if len(seen) != composerTries || seen[0].RequestID == "" {
				t.Fatalf("asked %d times: %+v", len(seen), seen)
			}
			for _, c := range seen {
				if c.RequestID != seen[0].RequestID || c.Operation != seen[0].Operation {
					t.Fatalf("the choice was asked for as another one: %+v", seen)
				}
			}
			if said := composerChatText(w); strings.Contains(said, " is now ") {
				t.Fatalf("it is shown as done:\n%s", said)
			}
			if row := composerText(w); strings.Contains(row, "Setting ") {
				t.Fatalf("it still looks under way:\n%s", row)
			}
		})
	}
}

// answerLater is a host that has taken a choice and never says how it ended.
type answerLater struct {
	control.Client
	asked int
	ids   map[string]bool
}

func (h *answerLater) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if ctx.Err() != nil {
		return control.SessionReply{}, ctx.Err()
	}
	h.asked++
	h.ids[c.RequestID] = true
	return control.SessionReply{State: control.Accepted}, nil
}

// A choice that the host took and does not finish ends after its time, as one
// whose outcome is not known.
func TestChoiceThatTheHostNeverFinishes(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-late-choice", false)
	synctest.Test(t, func(t *testing.T) {
		host := &answerLater{ids: map[string]bool{}}
		w.executionClient = host
		start := time.Now()
		_, err := w.composerDo(context.Background(), "chat-1", control.ChooseModel{Model: "deep"})
		if err == nil || !strings.Contains(err.Error(), "gave no answer in time") || composerRefused(err) {
			t.Fatalf("after the wait: %v", err)
		}
		if waited := time.Since(start); waited != composerWait {
			t.Fatalf("it ended after %v", waited)
		}
		if host.asked < 2 || len(host.ids) != 1 {
			t.Fatalf("asked %d times under %d IDs", host.asked, len(host.ids))
		}
	})
}

// A second choice waits for the first one: each is done once, in order.
func TestTwoChoicesAtOnce(t *testing.T) {
	w, h := choosingComposer(t)
	hold := make(chan struct{})
	h.answer = func(c control.SessionCommand) (control.SessionReply, error, bool) {
		if _, model := c.Operation.(control.ChooseModel); model {
			<-hold
		}
		return control.SessionReply{}, nil, false
	}
	composerPress(t, w, KeyEvent{Type: KeyAltP}, KeyEvent{Type: KeyDown}, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the first choice", func() bool { return len(h.commands()) == 1 })
	composerPress(t, w, KeyEvent{Type: KeyAltM}, KeyEvent{Type: KeyEnter})
	if said := composerChatText(w); !strings.Contains(said, "Still setting the model Deep. Choose again when that is done.") {
		t.Fatalf("the second choice is answered with\n%s", said)
	}
	close(hold)
	chatWaitFor(t, "the first to end", func() bool { return strings.Contains(composerChatText(w), "The model is now Deep") })
	composerPress(t, w, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the second to end", func() bool { return strings.Contains(composerChatText(w), "The mode is now plan") })
	want := []control.SessionOperation{control.ChooseModel{Model: "deep"}, control.ChooseMode{Mode: "plan"}}
	if got := h.operations(); !slices.Equal(got, want) {
		t.Fatalf("the host did %v", got)
	}
}

func pictureFiles(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return strings.Join(paths, "\n")
}

// A message takes a limited number of pictures; the owner reads which were left
// out, and the message goes with the others.
func TestMessageWithTooManyPictures(t *testing.T) {
	w, h := choosingComposer(t)
	names := []string{"p1.png", "p2.png", "p3.png", "p4.png", "p5.png", "p6.png", "p7.png", "p8.png", "p9.png"}
	if app.MessagePictures != len(names)-1 {
		t.Fatalf("a message takes %d pictures", app.MessagePictures)
	}
	composerPress(t, w, KeyEvent{Type: KeyPaste, Paste: pictureFiles(t, names...)})
	if said := composerChatText(w); !strings.Contains(said, "A message takes at most 8 pictures. Left out: p9.png.") {
		t.Fatalf("the owner reads\n%s", said)
	}
	attached := func() (n int) {
		w.chatLine.mu.Lock()
		defer w.chatLine.mu.Unlock()
		for _, p := range w.chatLine.pictures {
			if p.id != "" {
				n++
			}
		}
		return n
	}
	chatWaitFor(t, "the pictures", func() bool { return attached() == app.MessagePictures })
	composerType(t, w, "look")
	composerPress(t, w, KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the message", func() bool { h.composerHost.mu.Lock(); defer h.composerHost.mu.Unlock(); return len(h.sent) == 1 })
	if n := len(strings.Split(h.sent[0].Attachments, ",")); n != app.MessagePictures {
		t.Fatalf("the message has %d pictures", n)
	}
}

type otherChat struct{ journalChat }

func (otherChat) ConversationID() string { return "chat-2" }

// A picture that is still handed over when another conversation opens does not
// go into that one.
func TestPictureOfAnotherConversation(t *testing.T) {
	w, h := choosingComposer(t)
	hold, done := make(chan struct{}), make(chan struct{})
	h.answer = func(c control.SessionCommand) (control.SessionReply, error, bool) {
		if _, picture := c.Operation.(control.PutAttachment); !picture {
			return control.SessionReply{}, nil, false
		}
		<-hold
		defer close(done)
		return control.SessionReply{State: control.Completed, Attachment: &control.Attachment{ID: "pic-1"}}, nil, true
	}
	composerPress(t, w, KeyEvent{Type: KeyPaste, Paste: pictureFiles(t, "a.png")})
	chatWaitFor(t, "the hand-over", func() bool { return len(h.commands()) == 1 })
	if got := h.commands()[0].Session; got != "chat-1" {
		t.Fatalf("the picture goes to %q", got)
	}
	w.chat.mu.Lock()
	w.chat.tr = otherChat{w.chat.tr.(journalChat)}
	w.chat.mu.Unlock()
	composerText(w)
	close(hold)
	<-done
	w.chatLine.mu.Lock()
	left := len(w.chatLine.pictures)
	w.chatLine.mu.Unlock()
	if left != 0 || strings.Contains(composerText(w), "a.png") {
		t.Fatalf("%d pictures are in the next conversation", left)
	}
}

// The help names for each provider what it has, what it lacks and what it has not
// said yet.
func TestMessageHelpOfEachProvider(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		provider string
		facts    control.SessionFacts
		want     map[string]string
	}{
		{"claude", control.SessionFacts{Commands: []control.ProviderCommand{{Name: "compact"}, {Name: "review"}},
			Can: control.Abilities{Stop: &yes, Pictures: &yes, Question: &yes}},
			map[string]string{"/ commands": "2 of Claude Code", "paste a picture file": "attaches it", "questions with choices": "offered", "choose an agent": "Claude Code does not offer it here", "add to the running turn": "not known yet"}},
		{"codex", control.SessionFacts{Can: control.Abilities{Steer: &yes, Copy: &yes},
			Level: control.Choices{Current: "high", Options: []control.Choice{{ID: "low"}, {ID: "high"}}}},
			map[string]string{"/ commands": "not known yet", "add to the running turn": "offered", "copy the conversation": "offered", "Shift+Tab thinking level": "high (2 to choose from)"}},
		{"opencode", control.SessionFacts{Commands: []control.ProviderCommand{}, Mode: control.Choices{Current: "build", Options: []control.Choice{{ID: "build"}, {ID: "plan"}}}},
			map[string]string{"/ commands": "OpenCode does not offer it here", "choose an agent": "its agents are its modes: Alt+M", "Alt+M mode": "build (2 to choose from)"}},
		{"agy", control.SessionFacts{Can: control.Abilities{Pictures: &no}, Level: control.Choices{Options: []control.Choice{}}},
			map[string]string{"paste a picture file": "does not offer it here", "Shift+Tab thinking level": "does not offer it here", "to-do list": "not known yet"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			rows := map[string]string{}
			for _, row := range w.composerHelp(composerChat{id: "chat-1", provider: tc.provider, facts: &tc.facts}) {
				rows[row.text] = row.detail
			}
			for key, want := range tc.want {
				if !strings.Contains(rows[key], want) {
					t.Errorf("%q says %q, want %q", key, rows[key], want)
				}
			}
			for _, key := range []string{"@ files", "Up, Down", "Ctrl+G", "Ctrl+Y", "Esc"} {
				if rows[key] == "" {
					t.Errorf("%q is not explained", key)
				}
			}
		})
	}
}
