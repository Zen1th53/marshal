package terminal

import (
	"context"
	"strings"
	"testing"
)

// The adviser can answer with another model than the one chosen: an engine does that by
// itself in the mode in which it only reads. The name over its reply is that of the model
// that answered, as in the line under it, live and after a restart.
func TestTheHeadingNamesTheModelThatAnswered(t *testing.T) {
	const answered, chosen = "Engine Two Deep · the second", "Engine Two Swift · the second"
	facts := Facts{Engine: "Engine Two", Model: "Deep", TokensOut: 3}
	lead := Choice{EngineID: "one", ModelID: "large"}
	headings := func(w *window) (all []string) {
		for _, e := range w.main.all() {
			if strings.HasSuffix(e.Text, "· the second") {
				all = append(all, e.Text)
			}
		}
		return all
	}

	live, tt := column(t)
	live.take(live.main, tt, Event{Kind: TextPiece, Second: true, Text: "Mind the drain."})
	live.addDuringReply(live.main, "And the fence.", nil, "14:03")
	live.take(live.main, tt, Event{Kind: TextPiece, Text: "I do."})
	live.take(live.main, tt, Event{Kind: Finished, Second: true, Facts: facts})
	restarted, _ := column(t)
	restarted.main.turn = nil
	restarted.show("c9", []Past{{FromUser: true, Text: "Dig.", Second: swift},
		{By: lead, Pieces: inOne("Done."), Facts: Facts{TokensOut: 11}},
		{By: swift, BySecond: true, Pieces: inOne("Mind the drain."), Facts: facts}})
	// The list of the engines can come once more, and the names are written again.
	for when, w := range map[string]*window{"live": live, "after a restart": restarted} {
		for _, again := range []bool{false, true} {
			if again {
				for _, e := range w.main.all() {
					w.renameHead(w.main.holds(e.Key), w.main.holds(e.Key).entry(e.Key))
				}
			}
			got := headings(w)
			if len(got) == 0 || strings.Contains(strings.Join(got, "\n"), chosen) || got[0] != answered {
				t.Errorf("%s, written again %t: %q", when, again, got)
			}
		}
	}

	// An earlier reply keeps the name of the model that wrote it.
	later, tt := column(t)
	later.main.turn = nil
	later.show("c9", []Past{{FromUser: true, Text: "Dig.", Second: swift},
		{By: swift, BySecond: true, Pieces: inOne("Yes."), Facts: Facts{Engine: "Engine Two", Model: "Swift"}},
		{FromUser: true, Text: "Again.", Second: swift},
		{By: swift, BySecond: true, Pieces: inOne("Yes."), Facts: facts}})
	if got := headings(later); len(got) != 2 || got[0] != chosen || got[1] != answered {
		t.Errorf("two turns: %q", got)
	}
}

// The name is told at the end of a round of the adviser already, long before its reply ends.
func TestTheHeadingIsNamedAfterARound(t *testing.T) {
	w, tt := column(t)
	x := Exchange{Number: 1, Kind: ExchangeGuidance}
	w.take(w.main, tt, Event{Kind: Exchanged, Second: true, Exchange: x})
	w.take(w.main, tt, Event{Kind: TextPiece, Second: true, Text: "Mind the drain."})
	x.Result = ResultGiven
	w.take(w.main, tt, Event{Kind: Exchanged, Second: true, Exchange: x, Facts: Facts{Engine: "Engine Two", Model: "Deep"}})
	var got []string
	for _, e := range w.main.all() {
		if strings.HasSuffix(e.Text, "· the second") {
			got = append(got, e.Text)
		}
	}
	if len(got) != 1 || got[0] != "Engine Two Deep · the second" {
		t.Fatalf("%q", got)
	}
}

// A reply that failed has no line of facts, and after a restart it still has the name of
// the model that answered before it failed.
func TestTheHeadingOfAFailedReplyAfterARestart(t *testing.T) {
	w, _ := column(t)
	w.main.turn = nil
	w.show("c9", []Past{{FromUser: true, Text: "Dig.", Second: swift},
		{By: Choice{EngineID: "one", ModelID: "large"}, Pieces: inOne("Done."), Facts: Facts{TokensOut: 11}},
		{By: swift, BySecond: true, Failure: usedUpWhy, Answered: "Deep", Pieces: inOne("Mind the drain.")}})
	lines, _ := drawn(w)
	if !strings.Contains(lines, "Engine Two Deep · the second") || strings.Contains(lines, "Engine Two Swift") || strings.Contains(lines, "Engine Two · Deep") {
		t.Fatal(lines)
	}
}

// The message that passes advice on names who wrote it, which is the name over the reply.
func TestAdviceIsOfTheModelThatAnswered(t *testing.T) {
	for _, restart := range []bool{false, true} {
		w, needs, _, _ := two()
		facts := Facts{Engine: "Engine Two", Model: "Deep", TokensOut: 3}
		needs.OpenConversation = func(context.Context, string) ([]Past, error) {
			return []Past{{FromUser: true, Text: "Dig.", Second: swift},
				{By: Choice{EngineID: "one", ModelID: "large"}, Pieces: inOne("Done.")},
				{By: swift, BySecond: true, Pieces: inOne("By the fence."), Facts: facts}}, nil
		}
		s := sit(t, needs)
		s.sees("Engine One Large")
		if restart {
			s.menu("Conversations")
			s.tap("Name the project's parts")
		} else {
			s.add()
			s.say(w, "Dig.")
			s.ends(w, Event{Kind: TextPiece, Text: "Done."}, Event{Kind: TextPiece, Second: true, Text: "By the fence."},
				Event{Kind: Finished}, Event{Kind: Finished, Second: true, Facts: facts})
		}
		s.tap("[ Let the lead act on this ]")
		m := <-w.sent
		<-w.turn
		if m.Text != "Act on this advice of Engine Two Deep:\n\nBy the fence." {
			t.Errorf("after a restart %t: %q", restart, m.Text)
		}
		s.ends(w, Event{Kind: Finished})
	}
}

// A message without an adviser asks for no discussion.
func TestNoAdviserNoDiscussion(t *testing.T) {
	w, _ := column(t)
	w.second = Choice{}
	if m := w.withSecond(Message{Discuss: true}); m.Discuss {
		t.Fatalf("%+v", m)
	}
}
