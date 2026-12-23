package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// The Marshal's conversation goes on in another session of a provider, and then
// in the first one again. Each is told, once, what it did not hear, in front of
// the owner's message. The journal has every turn in order and the message as the
// owner wrote it.
func TestNextProviderIsToldTheConversation(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	conversation, sessions := "", map[string]string{}
	open := func(session string) *hostChat { // each new one is another session of the provider
		t.Helper()
		if err := h.NativeTransport().StopNativeChat(); err != nil {
			t.Fatal(err)
		}
		driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
		launch := marshalTestLaunch(t, driver.factory())
		launch.Conversation, launch.ProviderSession = conversation, session
		view, fresh, err := h.LaunchNativeChat(t.Context(), launch)
		if err != nil || !fresh {
			t.Fatalf("fresh %v, %v", fresh, err)
		}
		conversation = view.ConversationID()
		return &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	}
	talk := func(c *hostChat, id, text, reply string) string {
		t.Helper()
		if _, err := c.Send(t.Context(), HostMessage{ID: id, Text: text}); err != nil {
			t.Fatal(err)
		}
		c.received(id)
		c.driver.Say(reply)
		c.driver.Finish()
		c.idle()
		got := c.driver.script.Received()
		return got[len(got)-1].Text
	}

	first := open("session-a")
	if got := talk(first, "one", "my token=abcdefgh12345678 is here", "answer one"); got != "my token=abcdefgh12345678 is here" {
		t.Fatalf("a first message became %q", got)
	}
	sessions["first"] = first.State().Conversation.ProviderSession

	second := open("")
	if second.ID() == first.ID() {
		t.Fatal("another session of the provider got into the conversation")
	}
	got := talk(second, "two", "and now?", "answer two")
	if importer.WithoutEarlier(got) != "and now?" || !strings.Contains(got, "answer one") || strings.Contains(got, "abcdefgh12345678") || !strings.Contains(got, redaction.Marker) {
		t.Errorf("the second provider got %q", got)
	}
	if got := talk(second, "three", "go on", "answer three"); got != "go on" {
		t.Errorf("it was told twice: %q", got)
	}

	back := open(sessions["first"])
	if back.ID() != first.ID() {
		t.Fatal("the first session was not continued")
	}
	got = talk(back, "four", "hello again", "answer four")
	if strings.Contains(got, "answer one") || strings.Index(got, "answer two") < 0 || strings.Index(got, "answer two") > strings.Index(got, "answer three") {
		t.Errorf("the first provider got %q", got)
	}

	page, err := ReadSessionTranscript(t.Context(), back.journal, hostlog.TranscriptCursor{Session: back.ID()}, 200)
	if err != nil {
		t.Fatal(err)
	}
	var shown []string
	for _, r := range page.Records {
		switch {
		case r.State == TranscriptRunning:
			shown = append(shown, r.Turn.ID)
		case r.Event.Kind == chattransport.EventHandOver:
			shown = append(shown, r.Event.Text)
		}
	}
	want := "one|continued with Claude · 1 earlier turn given to it|two|three|continued with Claude in its own session · 2 turns since then given to it|four"
	if strings.Join(shown, "|") != want {
		t.Errorf("the owner reads %q", shown)
	}
}

func TestEarlierConversationForAProvider(t *testing.T) {
	var turns []earlierTurn
	for i := range 5 {
		turn := earlierTurn{id: fmt.Sprint(i), message: fmt.Sprintf("message %d", i)}
		for _, p := range []transcriptPayload{
			{Event: "text_delta", Message: "m", Text: "draft"},
			{Event: "text", Message: "m", Text: "before the tool"},
			{Event: "tool_use", Tool: "t", ToolName: "Bash"},
			{Event: "tool_result", Tool: "t", Failed: i == 4},
			{Event: "text", Message: "m", Text: strings.Repeat("ж", 500)},
		} {
			turn.follow(p)
		}
		turns = append(turns, turn)
	}
	if got := turns[4].String(); got != "## Owner\nmessage 4\n## Marshal\nbefore the tool\n[tool Bash: failed]\n"+strings.Repeat("ж", 500)+"\n" {
		t.Errorf("a turn is %q", got)
	}
	if left := earlierFits(turns, 1<<20); left != 0 {
		t.Errorf("%d left out of what fits", left)
	}
	size := len(turns[4].String()) + 1
	left := earlierFits(turns, 2*size)
	text := tellEarlier(turns, left, 2*size, false, false)
	if left != 3 || !strings.Contains(text, "earlier part of this conversation (3 turns) is not included") ||
		strings.Contains(text, "message 2") || strings.Index(text, "message 3") > strings.Index(text, "message 4") {
		t.Errorf("%d left out: %q", left, text)
	}
	// The newest turn goes over even when it is too long, and says so.
	if left := earlierFits(turns, 100); left != 4 || !strings.Contains(tellEarlier(turns, left, 100, false, false), "characters of this turn are not included") {
		t.Errorf("%d left out", left)
	}
}
