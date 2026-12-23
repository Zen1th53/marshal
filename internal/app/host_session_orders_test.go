package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// An order that Marshal carried out stands in the conversation as a whole turn,
// also while the agent answers. The agent is never told of it, and nobody can go
// back to it.
func TestOrdersStandInTheConversation(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	said := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	chat.refuses(control.NoteOrder{Said: said}, model.ErrInvalid, "empty")
	chat.say("one")
	chat.received("one")
	order := control.NoteOrder{Said: said, Text: "merge order-1", Answer: "Merged. token=abcdefgh12345678"}
	if _, err := twice(t, chat, order); err != nil {
		t.Fatal(err)
	}
	fake.Finish()
	chat.idle()
	chat.receivedAre("one")

	page, err := ReadSessionTranscript(t.Context(), chat.journal, hostlog.TranscriptCursor{Session: chat.ID()}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var own []SessionTranscriptRecord
	for _, r := range page.Records {
		if r.Own {
			own = append(own, r)
		}
	}
	if len(own) != 3 || own[0].Turn.Text != "merge order-1" || !own[0].At.Equal(said) || !strings.Contains(own[1].Event.Text, redaction.Marker) || own[2].Engine != orderEngine {
		t.Fatalf("%+v", own)
	}

	shown, err := chat.sessions.shown(t.Context(), chat.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cutBefore(shown, control.Ref(own[0].Turn.ID)); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("back to an order: %v", err)
	}
	if entry, _, err := chat.sessions.entry(t.Context(), chat.State().Conversation); err != nil || entry.Title == "merge order-1" {
		t.Errorf("%+v %v", entry, err)
	}

	// Another conversation shows it too, and its provider is told of the rest.
	next, err := OpenSessionTranscript(t.Context(), chat.journal, "next", nil)
	if err != nil {
		t.Fatal(err)
	}
	carried, err := next.missing(shown, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(carried, func(p transcriptPayload) bool { return p.Own && p.Text == "merge order-1" }) {
		t.Errorf("not carried: %+v", carried)
	}
	if err := next.Carry(t.Context(), 1, carried); err != nil {
		t.Fatal(err)
	}
	records, err := chat.sessions.shown(t.Context(), "next")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := readUntold(records, false); err != nil || len(u.turns) != 1 || u.turns[0].message == "merge order-1" {
		t.Errorf("%+v %v", u, err)
	}
}

// What was added stands under its turn, once, and another provider hears of it.
func TestAddedMessageStandsUnderItsTurn(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	chat.say("one")
	chat.received("one")
	if _, err := twice(t, chat, control.AddToTurn{Turn: "one", Message: "more", Text: "also this\nand that"}); err != nil {
		t.Fatal(err)
	}
	fake.Finish()
	chat.idle()
	shown, err := chat.sessions.shown(t.Context(), chat.ID())
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	var turn earlierTurn
	for _, r := range shown {
		p, err := decodeTranscript(r)
		if err != nil {
			t.Fatal(err)
		}
		if turn.follow(p); p.Note == control.NoteAdded && p.Turn == "one" {
			details = append(details, p.Detail)
		}
	}
	if !slices.Equal(details, []string{"You added: also this and that"}) || !strings.Contains(turn.String(), "[the owner added meanwhile: also this and that]") {
		t.Errorf("%q, told as %q", details, turn.String())
	}
}
