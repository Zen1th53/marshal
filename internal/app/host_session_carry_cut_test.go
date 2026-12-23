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

// The conversation that the owner is in nearly fills the journal, and the provider
// changes. Its text is not removed before it was handed over.
func TestMakingRoomKeepsTheConversationThatIsHandedOver(t *testing.T) {
	hostJournalBytes = 4 << 20
	t.Cleanup(func() { hostJournalBytes = 0 })
	c := newCarriedChat(t)
	c.change("session-a")
	first := c.ID()
	c.talk("one", "question one", "answer one")
	for {
		used, limit, err := c.journal.Room(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if float64(used) > hostRoomStart*float64(limit) {
			break
		}
		if _, err := c.journal.Append(t.Context(), first, hostlog.Entry{Kind: "filler", Payload: make(hostlog.Payload, 50_000)}); err != nil {
			t.Fatal(err)
		}
	}
	c.change("")
	if _, cut, err := c.sessions.kept(t.Context(), first); err != nil || cut {
		t.Errorf("the first conversation was cut: %v, %v", cut, err)
	}
	if got := c.talk("two", "question two", "answer two"); !strings.Contains(got, "answer one") {
		t.Errorf("the second provider got %q", got)
	}
}

func TestNewestTurnsThatFit(t *testing.T) {
	turn := func(id string, bytes int) []transcriptPayload {
		return []transcriptPayload{{Turn: id, State: TranscriptRunning, Text: id}, {Turn: id, Event: "text", Text: strings.Repeat("w", bytes)}, {Turn: id, Event: "result"}}
	}
	records := slices.Concat(turn("one", 10_000), turn("two", 10_000), turn("three", 100))
	for room, want := range map[int64]string{0: "", 5_000: "three", 20_000: "two", 1 << 20: "one"} {
		got := newestThatFit(records, room)
		if want == "" && len(got) > 0 || want != "" && (len(got) == 0 || got[0].Turn != want || got[0].State == "") {
			t.Errorf("into %d bytes go %d records", room, len(got))
		}
	}
	// The first turn goes on after the second has begun.
	overlap := slices.Concat(turn("one", 10_000)[:2], turn("two", 100), turn("one", 10_000)[2:])
	if got := newestThatFit(overlap, 5_000); len(got) != 0 {
		t.Errorf("half a turn: %+v", got)
	}
}
