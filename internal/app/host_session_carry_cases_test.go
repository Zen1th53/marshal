package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/memory/importer"
)

// carriedChat is the Marshal's conversation, which goes on with one provider
// session after another.
type carriedChat struct {
	*hostChat
	conversation string
}

func newCarriedChat(t *testing.T) *carriedChat {
	t.Helper()
	hostTestHome(t)
	return &carriedChat{hostChat: &hostChat{t: t, host: serveTestHost(t, diffTestRepo(t))}}
}

// change goes on in a session of the provider, a new one when it is empty.
func (c *carriedChat) change(session string) {
	c.t.Helper()
	if err := c.host.NativeTransport().StopNativeChat(); err != nil {
		c.t.Fatal(err)
	}
	driver := newHostChatDriver(allAbilities)
	launch := marshalTestLaunch(c.t, driver.factory())
	launch.Conversation, launch.ProviderSession = c.conversation, session
	view, fresh, err := c.host.LaunchNativeChat(c.t.Context(), launch)
	if err != nil || !fresh {
		c.t.Fatalf("fresh %v, %v", fresh, err)
	}
	c.conversation = view.ConversationID()
	c.HostSession, c.driver = view.Conversation(), driver
}

func (c *carriedChat) send(id, text string) {
	c.t.Helper()
	if _, err := c.Send(c.t.Context(), HostMessage{ID: id, Text: text}); err != nil {
		c.t.Fatal(err)
	}
}

// answered lets the provider answer a message and returns the message as the
// provider got it.
func (c *carriedChat) answered(id, reply string) string {
	c.t.Helper()
	c.received(id)
	got := c.driver.script.Received()
	c.driver.Say(reply)
	c.driver.Finish()
	c.idle()
	return got[len(got)-1].Text
}

func (c *carriedChat) talk(id, text, reply string) string {
	c.t.Helper()
	c.send(id, text)
	return c.answered(id, reply)
}

// shownTurns are the owner's messages and the lines between two providers.
func (c *carriedChat) shownTurns() (shown []string) {
	c.t.Helper()
	for cursor := (hostlog.TranscriptCursor{Session: c.ID()}); ; {
		page, err := ReadSessionTranscript(c.t.Context(), c.journal, cursor, 200)
		if err != nil {
			c.t.Fatal(err)
		}
		for _, r := range page.Records {
			switch {
			case r.State == TranscriptRunning:
				shown = append(shown, r.Turn.ID)
			case r.Event.Kind == chattransport.EventHandOver:
				shown = append(shown, r.Event.Text)
			}
		}
		if cursor = page.Next; len(page.Records) == 0 || cursor.Seq >= page.Head {
			return shown
		}
	}
}

// Three sessions in a row: the last one is told every turn once, in order, and
// each change has its line where it happened.
func TestConversationOverThreeProviders(t *testing.T) {
	c := newCarriedChat(t)
	c.change("")
	c.talk("one", "question one", "answer one")
	c.change("")
	c.talk("two", "question two", "answer two")
	c.change("")
	got := c.talk("three", "question three", "answer three")
	at := -1
	for _, text := range []string{"question one", "answer one", "question two", "answer two", "question three"} {
		next := strings.Index(got, text)
		if next <= at || strings.Count(got, text) != 1 {
			t.Fatalf("%q is not there once and in its place:\n%s", text, got)
		}
		at = next
	}
	want := "one|continued with Claude · 1 earlier turn given to it|two|continued with Claude · 2 earlier turns given to it|three"
	if shown := strings.Join(c.shownTurns(), "|"); shown != want {
		t.Errorf("the owner reads\n%s\nwant\n%s", shown, want)
	}
}

// The first message after a change can fail. The provider did not hear it, so
// the next message tells the conversation again, and the one after that not.
func TestEarlierConversationIsToldAgainAfterAFailure(t *testing.T) {
	c := newCarriedChat(t)
	c.change("")
	c.talk("one", "question one", "answer one")
	c.change("")
	c.driver.script.Fail(sessiontest.StepResult, sessiontest.Refuse)
	c.send("two", "question two")
	c.received("two")
	c.driver.Finish()
	c.idle()
	if got := c.talk("three", "question three", "answer three"); !strings.Contains(got, "answer one") || importer.WithoutEarlier(got) != "question three" {
		t.Errorf("after the failure the provider got %q", got)
	}
	if got := c.talk("four", "question four", "answer four"); got != "question four" {
		t.Errorf("it was told twice: %q", got)
	}
}

// The provider changes while the Marshal answers and another message waits. The
// next one is told that the answer was cut off, and gets the waiting message.
func TestProviderChangesDuringAnAnswer(t *testing.T) {
	c := newCarriedChat(t)
	c.change("")
	c.talk("one", "question one", "answer one")
	c.send("two", "question two")
	c.received("two")
	c.driver.Say("half an answer")
	c.until("the half answer is saved", func() bool { return strings.Contains(c.transcriptText(), "half an answer") })
	c.send("three", "question three")
	c.change("")
	// It goes out by itself or, held by the change, when the owner lets it.
	for _, m := range c.open() {
		if m.Held {
			if err := c.Queue().Continue(t.Context()); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	c.until("the waiting message goes out", func() bool { return len(c.driver.script.Received()) == 1 })
	got := c.driver.script.Received()[0].Text
	if importer.WithoutEarlier(got) != "question three" {
		t.Fatalf("the new provider got %q", got)
	}
	half, cut := strings.Index(got, "half an answer"), strings.Index(got, "[this answer was cut off]")
	if half < 0 || cut < half || strings.Count(got, "question three") != 1 {
		t.Errorf("the cut answer is told as %q", got)
	}
}

// More than the budget: the newest turns go over whole, the owner and the
// provider are told how many are missing. One turn longer than the budget goes
// over with its middle left out.
func TestLongConversationForTheNextProvider(t *testing.T) {
	c := newCarriedChat(t)
	c.change("")
	part := strings.Repeat("word ", 9<<10/5) // 9 KB; the budget is 96 KB
	for i := range 14 {
		c.talk(fmt.Sprint("m", i), fmt.Sprintf("question %d.", i), fmt.Sprintf("start %d. %s end %d.", i, part, i))
	}
	c.change("")
	got := c.talk("next", "go on", "yes")
	if len(got) > earlierBytes+4<<10 {
		t.Errorf("the provider got %d bytes", len(got))
	}
	if strings.Contains(got, "question 0.") || !strings.Contains(got, "end 13.") || !strings.Contains(got, "turns) is not included") {
		t.Errorf("the beginning is not left out: %.300q", got)
	}
	line := c.shownTurns()
	if last := line[len(line)-2]; !strings.HasPrefix(last, "continued with Claude · the last ") || !strings.HasSuffix(last, " not included") {
		t.Errorf("the owner reads %q", last)
	}

	// Longer than the budget, and still short enough to be kept whole.
	c = newCarriedChat(t)
	c.change("")
	c.talk("long", "question", "the beginning "+strings.Repeat("слово ", 110<<10/11)+" the end")
	c.change("")
	got = c.talk("next", "go on", "yes")
	if !strings.Contains(got, "the beginning") || !strings.Contains(got, "the end") || !strings.Contains(got, "characters of this turn are not included") || len(got) > earlierBytes+4<<10 {
		t.Errorf("a long turn became %d bytes: %.300q", len(got), got)
	}
}

// When the earlier conversation cannot be read, the owner is told and the
// conversation goes on.
func TestEarlierConversationThatCannotBeRead(t *testing.T) {
	c := newCarriedChat(t)
	old := startHostChat(t, c.host, "old", allAbilities)
	old.turn("one", "answer one")
	c.change("")
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.repeat(expired, old.ID(), c.State().Conversation.Generation); err == nil {
		t.Fatal("a journal that cannot be read gave no error")
	}
	page, err := old.journal.ReadTranscript(t.Context(), hostlog.TranscriptCursor{Session: old.ID()}, 200)
	if err != nil || len(page.Records) == 0 {
		t.Fatalf("%d records, %v", len(page.Records), err)
	}
	// A record of a newer version, which this one does not know how to read.
	if _, err := old.journal.AppendTranscript(t.Context(), old.ID(), hostlog.TranscriptEntry{Entry: hostlog.Entry{Kind: page.Records[0].Kind, Payload: []byte("not a record")}, Shown: true}); err != nil {
		t.Fatal(err)
	}
	c.goOnFrom(t.Context(), old.ID())
	if shown := c.shownTurns(); len(shown) != 1 || shown[0] != "continued with Claude · earlier turns not given: Marshal could not read or save them" {
		t.Errorf("the owner reads %q", shown)
	}
	if got := c.talk("two", "go on", "yes"); got != "go on" {
		t.Errorf("the provider got %q", got)
	}
}
