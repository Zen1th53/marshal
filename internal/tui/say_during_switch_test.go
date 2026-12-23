//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// waitingWords is a chat that answers while the owner's words wait behind it.
func waitingWords(t *testing.T) (*Workspace, *fakeChatTransport) {
	t.Helper()
	old := newFakeChatTransport()
	w, _ := sayingChat(t, old)
	if err := tellMarshal(t.Context(), w, "earlier"); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "the answer to run", func() bool { return w.marshalAnswering(w.chatNow()) })
	w.sayToMarshal(t.Context(), "waiting words")
	if said := w.sayEchoList(); len(said) != 1 || said[0].State != sayQueued {
		t.Fatalf("the words do not wait: %+v", said)
	}
	return w, old
}

// The owner's words wait while the work mode is saved or another conversation is
// chosen. They then go to the chat that is open, once.
func TestWaitingWordsGoOnAfterAChoice(t *testing.T) {
	for name, tc := range map[string]struct {
		begin   func(*Workspace) func()
		replace bool
	}{
		"the mode is saved, the chat stays":    {func(w *Workspace) func() { return w.chatBinding.beginModeWrite() }, false},
		"the mode is saved in another chat":    {func(w *Workspace) func() { return w.chatBinding.beginModeWrite() }, true},
		"the choice of a conversation is over": {func(w *Workspace) func() { return w.holdSaidForChoice() }, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, old := waitingWords(t)
			done := tc.begin(w)
			gets := old
			if tc.replace {
				gets = replaceChat(t, w)
			} else {
				endTurn(w, old)
				chatWaitFor(t, "the end of the answer", func() bool { return !w.marshalAnswering(w.chatNow()) })
			}
			time.Sleep(3 * sayPoll) // the time in which it would be sent
			if turnsWith(old, "waiting words")+turnsWith(gets, "waiting words") != 0 {
				t.Fatal("sent during the choice")
			}
			done()
			chatWaitFor(t, "the words", func() bool { return turnsWith(gets, "waiting words") == 1 })
			if tc.replace && turnsWith(old, "waiting words") != 0 {
				t.Error("the old chat got them too")
			}
		})
	}
}

// Words that waited in a conversation the owner left are not sent to the next
// one: they stay saved, and the answer says where.
func TestWaitingWordsStayWithTheConversationThatWasLeft(t *testing.T) {
	w, old := waitingWords(t)
	w.leaveSaidConversation()
	next := replaceChat(t, w)
	chatWaitFor(t, "the note", func() bool {
		return strings.Contains(quitOutput(w), "Your message was not sent: you changed conversations. /view chat pending shows its saved text.")
	})
	if turnsWith(old, "waiting words")+turnsWith(next, "waiting words") != 0 || w.composer.Text() != "" {
		t.Errorf("old %q, new %q, line %q", old.sentTurns(), next.sentTurns(), w.composer.Text())
	}
	saved, err := pendingPasteIntents(w.providerRoot())
	if err != nil || len(saved) != 1 {
		t.Errorf("saved: %+v, %v", saved, err)
	}
	w.sayToMarshal(t.Context(), "new words")
	chatWaitFor(t, "the next message", func() bool { return turnsWith(next, "new words") == 1 })
}

// After a change of the conversation the owner is told once how many messages
// stayed in the one before. Their lines leave this chat.
func TestMessagesThatStayedInTheEarlierConversation(t *testing.T) {
	waits := func(state string, marshal bool) control.QueuedMessage {
		return control.QueuedMessage{ID: control.Ref("m-" + state), State: state, FromMarshal: marshal}
	}
	for name, tc := range map[string]struct {
		queue      []control.QueuedMessage
		unreadable bool
		still      bool // the conversation did not change
		want       string
	}{
		"one":             {queue: []control.QueuedMessage{waits("intent", false)}, want: "1 message you wrote stays in the earlier conversation and was not sent. /view chat pending shows it."},
		"two":             {queue: []control.QueuedMessage{waits("intent", false), waits("refused", false)}, want: "2 messages you wrote stay in the earlier conversation and were not sent. /view chat pending shows them."},
		"only Marshal's":  {queue: []control.QueuedMessage{waits("intent", true)}},
		"answered or cut": {queue: []control.QueuedMessage{waits("completed", false), waits("uncertain", false)}},
		"unreadable":      {queue: []control.QueuedMessage{waits("intent", false)}, unreadable: true},
		"the same one":    {queue: []control.QueuedMessage{waits("intent", false)}, still: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, h := messagesWorkspace(t)
			h.waiting["chat-1"], h.unreadable = tc.queue, map[string]bool{"chat-1": tc.unreadable}
			now := "chat-2"
			if tc.still {
				now = "chat-1"
			}
			if err := saveChatBinding(w.providerRoot(), chatBinding{Provider: "codex", Conversation: now}); err != nil {
				t.Fatal(err)
			}
			w.sayNote(sayEcho{id: 1, turnID: "m-intent", Text: "words", State: sayQueued, handed: true})
			if got := w.leftWaiting(t.Context(), "chat-1"); got != tc.want {
				t.Errorf("told %q, want %q", got, tc.want)
			}
			if left := len(w.handedSaid()); left != 0 != tc.still {
				t.Errorf("%d lines are left in the chat", left)
			}
		})
	}
}

// "Open diff" opens the changes of the shown card. A card without changes and no
// card leave it to the working tree, and without that there is no such row.
func TestOpenDiffOpensTheCardOrTheWorkingTree(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "open-diff")
	t.Cleanup(w.Close)
	c := mountTestAttention(w)
	if c.attention.dock.HasDiff() {
		t.Fatal("the fixture has a card with changes")
	}
	ran := ""
	tree := PaletteAction{ID: "task.diff", Title: "Open the working-tree diff", Command: "/diff"}
	for name, tc := range map[string]struct {
		all  []PaletteAction
		want []string
	}{
		"the working tree": {[]PaletteAction{tree}, []string{"task.diff"}},
		"nothing to open":  {nil, nil},
		"not now":          {[]PaletteAction{{ID: "task.diff", Command: "/diff", Disabled: true}}, nil},
	} {
		var got []string
		for _, a := range w.consoleFunctions(c, tc.all) {
			if a.Title == "Open diff" {
				got, ran = append(got, a.ID), a.Command
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if ran != "/diff" {
		t.Errorf("the row runs %q", ran)
	}
}
