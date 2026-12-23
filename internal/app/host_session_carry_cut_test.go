package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/hostlog"
)

// cut removes the saved text of a conversation, as Marshal does to make room. The
// open one is closed first.
func (c *carriedChat) cut(id string) {
	c.t.Helper()
	if id == c.ID() {
		if err := c.host.NativeTransport().StopNativeChat(); err != nil {
			c.t.Fatal(err)
		}
	}
	extents, err := c.journal.Extents(c.t.Context())
	if err != nil {
		c.t.Fatal(err)
	}
	at := slices.IndexFunc(extents, func(e hostlog.Extent) bool { return e.Session == id })
	if at < 0 {
		c.t.Fatal("the conversation is not in the journal")
	}
	if _, err := cutConversation(c.t.Context(), c.journal, overConversation{HostConversation: mustKnow(c.t, c.sessions, id), through: extents[at].Head}); err != nil {
		c.t.Fatal(err)
	}
}

// A conversation whose old text was removed goes on and then changes the provider,
// there and back. Each is told what is still saved and what it did not hear, and
// the owner reads that older text is gone.
func TestCutConversationIsHandedOver(t *testing.T) {
	c := newCarriedChat(t)
	c.change("session-a")
	first := c.ID()
	c.talk("one", "question one", "answer one")
	c.cut(first)
	c.change("session-a")
	if c.ID() != first {
		t.Fatal("the first session was not continued")
	}
	c.talk("two", "question two", "answer two")

	c.change("")
	got := c.talk("three", "question three", "answer three")
	if !strings.Contains(got, "question two") || !strings.Contains(got, "answer two") || strings.Contains(got, "question one") || !strings.Contains(got, "the oldest part of what was said is not included") {
		t.Errorf("the second provider got %q", got)
	}
	const line = "continued with Claude · 1 earlier turn given to it · older ones left out: the saved conversations were nearly full"
	if shown := strings.Join(c.shownTurns(), "|"); shown != "two|"+line+"|three" {
		t.Errorf("the owner reads %q", shown)
	}

	c.change("session-a")
	got = c.talk("four", "question four", "answer four")
	if !strings.Contains(got, "After your last answer") || !strings.Contains(got, "answer three") || strings.Contains(got, "answer two") || strings.Contains(got, "oldest part") {
		t.Errorf("the first provider got %q", got)
	}
	want := "two|" + line + "|three|continued with Claude in its own session · 1 turn since then given to it|four"
	if shown := strings.Join(c.shownTurns(), "|"); shown != want {
		t.Errorf("the owner reads\n%s\nwant\n%s", shown, want)
	}

	// Opened once more it has nothing to complain about. It still cannot be copied.
	c.change("session-a")
	if trouble := c.State().Trouble; trouble != "" {
		t.Errorf("opened again it says %q", trouble)
	}
	if _, err := c.sessions.shown(t.Context(), first); !errors.Is(err, ErrTranscriptCut) {
		t.Errorf("a copy of it: %v", err)
	}
}

// The first conversation is cut while the second one, which has its turns too, goes
// on. Back in the first one, its provider is not told its own turns as those of
// another agent.
func TestCutConversationIsNotToldItsOwnTurns(t *testing.T) {
	c := newCarriedChat(t)
	c.change("session-a")
	first := c.ID()
	c.talk("one", "question one", "answer one")
	c.change("session-b")
	c.talk("two", "question two", "answer two")
	c.cut(first)
	c.change("session-a")
	if got := c.talk("three", "question three", "answer three"); !strings.Contains(got, "answer two") || strings.Contains(got, "answer one") {
		t.Errorf("the first provider got %q", got)
	}
	if shown := c.shownTurns(); len(shown) == 0 || slices.Contains(shown, "one") || !slices.Contains(shown, "continued with Claude in its own session · 1 turn since then given to it") {
		t.Errorf("the owner reads %q", shown)
	}
}

// Nothing is left to hand over, and the owner reads why.
func TestNothingIsLeftOfACutConversation(t *testing.T) {
	c := newCarriedChat(t)
	c.change("session-a")
	c.talk("one", "question one", "answer one")
	c.cut(c.ID())
	c.change("")
	if shown := c.shownTurns(); len(shown) != 1 || shown[0] != "continued with Claude · earlier turns not given: the saved conversations were nearly full" {
		t.Errorf("the owner reads %q", shown)
	}
	if got := c.talk("two", "question two", "answer two"); got != "question two" {
		t.Errorf("the next provider got %q", got)
	}
}
