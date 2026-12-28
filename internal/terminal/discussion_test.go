package terminal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
)

// discussed plays one turn in which the adviser guides, the lead objects, works, is
// objected to and repairs. Each exchange is told before its words and again with its
// result, as Two says.
func discussed() []Event {
	says := func(second bool, n int, kind ExchangeKind, result ExchangeResult, text string) []Event {
		return []Event{
			{Kind: Exchanged, Second: second, Exchange: Exchange{Number: n, Kind: kind}},
			{Kind: TextPiece, Second: second, Text: text},
			{Kind: Exchanged, Second: second, Exchange: Exchange{Number: n, Kind: kind, Result: result}},
		}
	}
	var events []Event
	for _, part := range [][]Event{
		says(true, 1, KindGuidance, ResultGiven, "Mind the drain."),
		says(false, 2, KindToAdviser, ResultAsked, "Which drain?"),
		says(true, 3, KindAnswer, ResultAgreed, "The old one."),
		{{Kind: TextPiece, Text: "I dug the bed."}},
		says(true, 4, KindLook, ResultObjected, "The drain is covered."),
		says(false, 5, KindRepair, 0, "I uncovered it."),
		says(true, 6, KindSecondLook, ResultAgreed, "Now it is right."),
	} {
		events = append(events, part...)
	}
	return events
}

// saved is the same turn as it is after a restart: each exchange once, before its words.
func saved() []Past {
	exchange := func(n int, kind ExchangeKind, result ExchangeResult) PastPiece {
		return PastPiece{Exchange: &Exchange{Number: n, Kind: kind, Result: result}}
	}
	return []Past{
		{FromUser: true, Text: "Dig a bed.", Choice: Choice{EngineID: "one", ModelID: "large"}, Second: swift},
		{By: Choice{EngineID: "one", ModelID: "large"}, Facts: Facts{TokensOut: 11}, Pieces: []PastPiece{
			exchange(2, KindToAdviser, ResultAsked), {Text: "Which drain?"}, {Text: "I dug the bed."},
			exchange(5, KindRepair, 0), {Text: "I uncovered it."}}},
		{By: swift, BySecond: true, Facts: Facts{TokensOut: 14}, Pieces: []PastPiece{
			exchange(1, KindGuidance, ResultGiven), {Text: "Mind the drain."},
			exchange(3, KindAnswer, ResultAgreed), {Text: "The old one."},
			exchange(4, KindLook, ResultObjected), {Text: "The drain is covered."},
			exchange(6, KindSecondLook, ResultAgreed), {Text: "Now it is right."}}},
	}
}

// column is a window with two models and a turn that is coming.
func column(t *testing.T) (*window, *turn) {
	t.Helper()
	_, needs, _, _ := two()
	g := newGlass(100, 60)
	w := newWindow(needs, device.Attach(strings.NewReader(""), g, 100, 60))
	t.Cleanup(func() { w.device.Close() })
	w.cols, w.rows, w.ctx = 100, 60, context.Background()
	w.engines, w.choice, _ = needs.Engines(w.ctx)
	w.main.conversation, w.second = "c9", swift
	tt := &turn{cancel: func() {}, since: time.Now()}
	tt.you = w.addYou(w.main, "Dig a bed.", nil, "14:02")
	w.main.turn = tt
	w.asks(w.main, tt, w.present(), w.second, Both)
	return w, tt
}

// said is the texts of one column, in their order.
func said(w *window, second bool) string {
	var lines []string
	in := false
	for _, e := range w.main.all() {
		if h, ok := w.main.heads[e.Key]; ok {
			in = h.second == second
			continue
		}
		if b := w.main.beside; b != nil {
			if h, ok := b.heads[e.Key]; ok {
				in = h.second == second
				continue
			}
		}
		if in && e.Text != "" {
			lines = append(lines, e.Text)
		}
	}
	// The column ends with its line of facts, which is not looked at here.
	got, _, _ := strings.Cut(strings.Join(lines, "\n"), "\nEngine ")
	return got
}

const (
	leadSaid = `To the adviser
Which drain?
The lead asked the adviser
I dug the bed.
Repair after the look
I uncovered it.`
	adviserSaid = `Guidance for the lead
Mind the drain.
The adviser gave its advice
The adviser answers
The old one.
The adviser agrees
Look at the result
The drain is covered.
The adviser objects
Second look
Now it is right.
The adviser agrees`
)

// Each exchange has its small line above its words and its result below them, the same
// while the reply is coming and after a restart.
func TestExchangesAreDrawn(t *testing.T) {
	w, tt := column(t)
	for _, e := range discussed() {
		w.take(w.main, tt, e)
	}
	for _, e := range []Event{{Kind: Finished, Facts: Facts{TokensOut: 11}}, {Kind: Finished, Second: true, Facts: Facts{TokensOut: 14}}} {
		w.take(w.main, tt, e)
	}
	w.end(w.main, tt)
	restarted, _ := column(t)
	restarted.main.turn = nil
	restarted.show("c9", saved())
	for name, w := range map[string]*window{"live": w, "after a restart": restarted} {
		for second, want := range map[bool]string{false: leadSaid, true: adviserSaid} {
			if got := said(w, second); got != want {
				t.Errorf("%s, the adviser's column %t:\n%s\nwant:\n%s", name, second, got, want)
			}
		}
	}
}

// A line of Marshal stands at its place in the adviser's column too.
func TestNoteInEitherColumn(t *testing.T) {
	w, tt := column(t)
	for _, second := range []bool{true, false} {
		for _, e := range []Event{{Kind: TextPiece, Text: "Before."}, {Kind: Note, Text: "A line of Marshal."}, {Kind: TextPiece, Text: "After."}} {
			e.Second = second
			w.take(w.main, tt, e)
		}
	}
	restarted, _ := column(t)
	restarted.main.turn = nil
	pieces := []PastPiece{{Text: "Before."}, {Note: "A line of Marshal."}, {Text: "After."}}
	restarted.show("c9", []Past{{FromUser: true, Text: "Dig.", Second: swift},
		{By: Choice{EngineID: "one", ModelID: "large"}, Pieces: pieces}, {By: swift, BySecond: true, Pieces: pieces}})
	for name, w := range map[string]*window{"live": w, "after a restart": restarted} {
		for _, second := range []bool{false, true} {
			if got := said(w, second); got != "Before.\nA line of Marshal.\nAfter." {
				t.Errorf("%s, the adviser's column %t:\n%s", name, second, got)
			}
		}
	}
}
