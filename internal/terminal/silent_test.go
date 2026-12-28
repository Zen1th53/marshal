package terminal

import (
	"strings"
	"testing"
)

const (
	heldBack  = "Marshal could not reuse this message, possibly because you forgot a memory — you can send your request as a new message."
	usedUpWhy = "The usage limit of your Played account is reached. It is free again at 14:23."
	goOnLead  = "Go on with Engine One Large only"
)

// drawn is every line of both columns, and every button under them.
func drawn(w *window) (lines, buttons string) {
	var l, b []string
	for _, e := range w.main.all() {
		l = append(l, e.Text)
		for _, c := range e.Choices {
			b = append(b, c.Label)
		}
	}
	return strings.Join(l, "\n"), strings.Join(b, "\n")
}

// heldInGuidance is a turn in which something was forgotten while the adviser guided, so
// that Marshal did not send the lead the message.
func heldInGuidance() (events []Event, past []Past) {
	guidance := Exchange{Number: 1, Kind: ExchangeGuidance, Result: ResultNothingToAdd}
	held := Exchange{Number: 2, Kind: ExchangeToAdviser, Result: ResultNotReached, Why: heldBack}
	events = []Event{
		{Kind: Exchanged, Second: true, Exchange: Exchange{Number: 1, Kind: ExchangeGuidance}},
		{Kind: Exchanged, Second: true, Exchange: guidance},
		{Kind: Exchanged, Exchange: Exchange{Number: 2, Kind: ExchangeToAdviser}},
		{Kind: Exchanged, Exchange: held},
		{Kind: Failed, Text: heldBack, Held: true},
		{Kind: Finished, Second: true},
	}
	lead := Choice{EngineID: "one", ModelID: "large"}
	past = []Past{{FromUser: true, Text: "Dig a bed.", Choice: lead, Second: swift},
		{By: lead, Failure: heldBack, Held: true, Pieces: []PastPiece{{Exchange: &held}}},
		{By: swift, BySecond: true, Pieces: []PastPiece{{Exchange: &guidance}}, Facts: Facts{TokensOut: 3}}}
	return events, past
}

// limitAtGuidance is a turn in which the adviser is at its limit and the lead goes on.
func limitAtGuidance() (events []Event, past []Past) {
	none := Exchange{Number: 1, Kind: ExchangeGuidance, Result: ResultNotReached, Why: usedUpWhy}
	on := Exchange{Number: 2, Kind: ExchangeToAdviser, Result: ResultWentOn}
	events = []Event{
		{Kind: Exchanged, Second: true, Exchange: Exchange{Number: 1, Kind: ExchangeGuidance}},
		{Kind: Exchanged, Second: true, Exchange: none},
		{Kind: Exchanged, Exchange: Exchange{Number: 2, Kind: ExchangeToAdviser}},
		{Kind: TextPiece, Text: "Done."},
		{Kind: Exchanged, Exchange: on},
		{Kind: Finished, Facts: Facts{TokensOut: 5}},
		{Kind: Failed, Second: true, Text: usedUpWhy},
	}
	lead := Choice{EngineID: "one", ModelID: "large"}
	past = []Past{{FromUser: true, Text: "Dig a bed.", Choice: lead, Second: swift},
		{By: lead, Pieces: []PastPiece{{Exchange: &on}, {Text: "Done."}}, Facts: Facts{TokensOut: 5}},
		{By: swift, BySecond: true, Failure: usedUpWhy, Pieces: []PastPiece{{Exchange: &none}}}}
	return events, past
}

// In a discussion the line about an exchange says what happened. Nobody "fell silent" and
// nobody "answered" in its place: the message was held back by Marshal, or the adviser was
// not reached. Where an engine gave no reply, going on without it stays one click; where
// Marshal held the message back no engine was asked, so leaving one out helps nothing.
func TestNobodyFellSilentInADiscussion(t *testing.T) {
	for name, c := range map[string]struct {
		turn   func() ([]Event, []Past)
		button string
	}{
		"held back after a Forget": {heldInGuidance, ""},
		"the adviser at its limit": {limitAtGuidance, goOnLead},
	} {
		t.Run(name, func(t *testing.T) {
			events, past := c.turn()
			live, tt := column(t)
			for _, e := range events {
				live.take(live.main, tt, e)
			}
			live.end(live.main, tt)
			restarted, _ := column(t)
			restarted.main.turn = nil
			restarted.show("c9", past)
			for when, w := range map[string]*window{"live": live, "after a restart": restarted} {
				lines, buttons := drawn(w)
				if strings.Contains(lines, "fell silent") || strings.Contains(lines, "has answered") {
					t.Errorf("%s:\n%s", when, lines)
				}
				if c.button == "" && strings.Contains(buttons, "Go on with") || !strings.Contains(buttons, c.button) {
					t.Errorf("%s, no %q among:\n%s", when, c.button, buttons)
				}
			}
		})
	}
}

// Where both failed there is nobody to go on with, whichever failed first.
func TestNobodyToGoOnWithInADiscussion(t *testing.T) {
	events, _ := limitAtGuidance()
	advisers := events[len(events)-1]
	leads := Event{Kind: Failed, Text: "The engine stopped."}
	for name, order := range map[string][]Event{"the lead first": {leads, advisers}, "the adviser first": {advisers, leads}} {
		w, tt := column(t)
		for _, e := range append(events[:3:3], order...) {
			w.take(w.main, tt, e)
		}
		w.end(w.main, tt)
		if lines, buttons := drawn(w); strings.Contains(buttons, "Go on with") {
			t.Errorf("%s:\n%s\nbuttons:\n%s", name, lines, buttons)
		}
	}
}

// The same where nothing was discussed, such as a message for one of the two.
func TestAMessageHeldBackSilencedNobody(t *testing.T) {
	w, tt := column(t)
	w.take(w.main, tt, Event{Kind: Failed, Text: heldBack, Held: true})
	w.take(w.main, tt, Event{Kind: Finished, Second: true})
	w.end(w.main, tt)
	lead := Choice{EngineID: "one", ModelID: "large"}
	restarted, _ := column(t)
	restarted.main.turn = nil
	restarted.show("c9", []Past{{FromUser: true, Text: "Dig.", Choice: lead, Second: swift},
		{By: lead, Failure: heldBack, Held: true},
		{By: swift, BySecond: true, Pieces: inOne("By the fence."), Facts: Facts{TokensOut: 3}}})
	for when, w := range map[string]*window{"live": w, "after a restart": restarted} {
		if lines, buttons := drawn(w); strings.Contains(lines, "fell silent") || strings.Contains(buttons, "Go on with") {
			t.Errorf("%s:\n%s\n%s", when, lines, buttons)
		}
	}
}

// One that is at its limit or signed out did not fall silent: its failure says why it gave
// no reply. Going on without it stays one click.
func TestOneThatSaidWhyDidNotFallSilent(t *testing.T) {
	signIn := &SignInPlace{Engine: "two"}
	for name, c := range map[string]struct {
		event Event
		past  Past
	}{
		"at its limit": {Event{Limited: true}, Past{Limited: true}},
		"signed out":   {Event{SignIn: signIn}, Past{SignIn: signIn}},
	} {
		t.Run(name, func(t *testing.T) {
			live, tt := column(t)
			e := c.event
			e.Kind, e.Second, e.Text = Failed, true, usedUpWhy
			live.take(live.main, tt, Event{Kind: Finished})
			live.take(live.main, tt, e)
			live.end(live.main, tt)
			restarted, _ := column(t)
			restarted.main.turn = nil
			failed := c.past
			failed.By, failed.BySecond, failed.Failure = swift, true, usedUpWhy
			restarted.show("c9", []Past{{FromUser: true, Text: "Dig.", Second: swift},
				{By: Choice{EngineID: "one", ModelID: "large"}, Pieces: inOne("Done."), Facts: Facts{TokensOut: 3}}, failed})
			for when, w := range map[string]*window{"live": live, "after a restart": restarted} {
				if lines, buttons := drawn(w); strings.Contains(lines, "fell silent") || !strings.Contains(buttons, goOnLead) {
					t.Errorf("%s:\n%s\nbuttons:\n%s", when, lines, buttons)
				}
			}
		})
	}
}
