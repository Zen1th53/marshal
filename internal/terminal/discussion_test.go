package terminal

import (
	"context"
	"slices"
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
		says(true, 1, ExchangeGuidance, ResultGiven, "Mind the drain."),
		says(false, 2, ExchangeToAdviser, ResultAsked, "Which drain?"),
		says(true, 3, ExchangeAnswer, ResultAgreed, "The old one."),
		says(false, 4, ExchangeToAdviser, ResultWentOn, "I dug the bed."),
		says(true, 5, ExchangeLook, ResultObjected, "The drain is covered."),
		says(false, 6, ExchangeRepair, ResultWentOn, "I uncovered it."),
		says(true, 7, ExchangeSecondLook, ResultAgreed, "Now it is right."),
	} {
		events = append(events, part...)
	}
	return events
}

// saved is the same turn as it is after a restart: each exchange once, before its words.
func saved() []Past {
	return []Past{
		{FromUser: true, Text: "Dig a bed.", Choice: Choice{EngineID: "one", ModelID: "large"}, Second: swift},
		{By: Choice{EngineID: "one", ModelID: "large"}, Facts: Facts{TokensOut: 11}, Pieces: slices.Concat(
			was(2, ExchangeToAdviser, ResultAsked, "Which drain?"), was(4, ExchangeToAdviser, ResultWentOn, "I dug the bed."),
			was(6, ExchangeRepair, ResultWentOn, "I uncovered it."))},
		{By: swift, BySecond: true, Facts: Facts{TokensOut: 14}, Pieces: slices.Concat(
			was(1, ExchangeGuidance, ResultGiven, "Mind the drain."), was(3, ExchangeAnswer, ResultAgreed, "The old one."),
			was(5, ExchangeLook, ResultObjected, "The drain is covered."), was(7, ExchangeSecondLook, ResultAgreed, "Now it is right."))},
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
	leadSaid = `2 · To the adviser
Which drain?
4 · The lead goes on
I dug the bed.
6 · Answer to the objection
I uncovered it.`
	adviserSaid = `1 · Guidance for the lead
Mind the drain.
3 · Answer to the lead
The old one.
The adviser agrees.
5 · Look at the result
The drain is covered.
The adviser objects.
7 · Second look at the result
Now it is right.
The adviser agrees.`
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

// Neither has an end until the discussion is over. In its pauses the one that is not
// speaking says whom it waits for, and both can still be stopped.
func TestPausesOfADiscussion(t *testing.T) {
	w, tt := column(t)
	w.needs.Two.Stop = func(context.Context, string, string, bool) error { return nil }
	check := func(at, lead, second string) {
		t.Helper()
		b := w.main.beside
		first, other := w.movingOf(w.main), w.movingOf(b)
		if first.Word != lead || other.Word != second || first.Stop.ID == "" || other.Stop.ID == "" {
			t.Errorf("%s: the lead %q %q, the adviser %q %q", at, first.Word, first.Stop.ID, other.Word, other.Stop.ID)
		}
		if first.Word == "Waiting for the adviser" && first.Thought != "" || other.Word == "Waiting for the lead" && other.Thought != "" {
			t.Errorf("%s: one that waits still shows a thought", at)
		}
	}
	take := func(e Event) { e.Turn = "t1"; w.take(w.main, tt, e) }
	take(Event{Kind: Exchanged, Second: true, Exchange: Exchange{Number: 1, Kind: ExchangeGuidance}})
	take(Event{Kind: Thinking, Second: true, On: true, Text: "The drain."})
	check("guidance", "Waiting for the adviser", "Thinking")
	take(Event{Kind: TextPiece, Second: true, Text: "Mind the drain."})
	take(Event{Kind: Exchanged, Second: true, Exchange: Exchange{Number: 1, Kind: ExchangeGuidance, Result: ResultGiven}})
	take(Event{Kind: Activity, Title: "Dig", State: ActivityStarted})
	check("the lead works", "Working", "Waiting for the lead")
	take(Event{Kind: Exchanged, Second: true, Exchange: Exchange{Number: 2, Kind: ExchangeLook}})
	take(Event{Kind: Activity, Second: true, Title: "Read a.md", State: ActivityStarted})
	check("the look", "Waiting for the adviser", "Working")
	take(Event{Kind: Exchanged, Second: true, Exchange: Exchange{Number: 2, Kind: ExchangeLook, Result: ResultObjected}})
	take(Event{Kind: Exchanged, Exchange: Exchange{Number: 3, Kind: ExchangeRepair}})
	take(Event{Kind: TextPiece, Text: "I uncover it."})
	check("the repair", "Writing", "Waiting for the lead")
}

// ended is a turn after a restart in which the adviser said these things.
func ended(second ...PastPiece) []Past {
	lead := Choice{EngineID: "one", ModelID: "large"}
	return []Past{{FromUser: true, Text: "Dig a bed.", Choice: lead, Second: swift},
		{By: lead, Pieces: inOne("Done."), Facts: Facts{TokensOut: 11}},
		{By: swift, BySecond: true, Pieces: second, Facts: Facts{TokensOut: 14}}}
}

func was(n int, kind ExchangeKind, result ExchangeResult, text string) []PastPiece {
	return []PastPiece{{Exchange: &Exchange{Number: n, Kind: kind, Result: result}}, {Text: text}}
}

// The button under the adviser's reply passes on an objection that is still open, and
// nothing else of what was said.
func TestActOnAnOpenObjection(t *testing.T) {
	guidance := was(1, ExchangeGuidance, ResultGiven, "Mind the drain.")
	open := ended(slices.Concat(guidance, was(2, ExchangeLook, ResultObjected, "The drain is covered."))...)
	twice := ended(slices.Concat(guidance, was(2, ExchangeLook, ResultObjected, "The drain is covered."),
		was(4, ExchangeSecondLook, ResultObjected, "It is still covered."))...)
	twice[1].Pieces = append(was(3, ExchangeRepair, "", "I uncovered it."), PastPiece{Text: "Done."})
	agreed := ended(slices.Concat(guidance, was(2, ExchangeLook, ResultObjected, "The drain is covered."),
		was(4, ExchangeSecondLook, ResultAgreed, "It is open."))...)
	repaired := ended(slices.Concat(guidance, was(2, ExchangeLook, ResultObjected, "The drain is covered."))...)
	repaired[1].Pieces = was(3, ExchangeRepair, "", "I uncovered it.")
	refused := ended(slices.Concat(guidance, was(2, ExchangeLook, ResultObjected, "The drain is covered."))...)
	refused[2].Pieces[2].Exchange.Refused, refused[2].Pieces[2].Exchange.Why = true, "The journal is full."
	before := ended(was(1, ExchangeAnswer, ResultObjected, "Still not there.")...)
	alone := ended(PastPiece{Text: "Dig by the fence."})

	for name, c := range map[string]struct {
		past  []Past
		words string // what the button passes on, "" for no button
	}{
		"an objection at the look":           {open, "The drain is covered."},
		"two that do not agree":              {twice, "It is still covered."},
		"agreed at the second look":          {agreed, ""},
		"repaired and not looked at again":   {repaired, "The drain is covered."},
		"an objection before the work":       {before, ""},
		"an objection that was refused":      {refused, ""},
		"a reply of the adviser on its own":  {alone, "Dig by the fence."},
		"an earlier turn without discussion": {slices.Concat(open, alone), "Dig by the fence."},
	} {
		t.Run(name, func(t *testing.T) {
			w, needs, _, _ := two()
			needs.OpenConversation = func(context.Context, string) ([]Past, error) { return c.past, nil }
			s := sit(t, needs)
			s.sees("Engine One Large")
			s.menu("Conversations")
			s.tap("Name the project's parts")
			s.sees("[ Swap ]")
			if c.words == "" {
				s.gone("[ Let the lead act on this ]")
				return
			}
			s.tap("[ Let the lead act on this ]")
			m := <-w.sent
			<-w.turn
			if m.To != OnlyLead || m.Text != "Act on this advice of Engine Two Swift:\n\n"+c.words {
				t.Fatalf("sent %q to %q", m.Text, m.To)
			}
			s.ends(w, Event{Kind: Finished})
		})
	}
}

// An answer that the adviser gave the user alone, and that may not go on, says why, asks for
// no verdict and has no button.
func TestARefusedAnswerToTheUser(t *testing.T) {
	past := ended(was(1, ExchangeDirect, ResultNoVerdict, "Dig by the fence.")...)
	past[2].Pieces[0].Exchange.Refused, past[2].Pieces[0].Exchange.Why = true, "The journal is full."
	_, needs, _, _ := two()
	needs.OpenConversation = func(context.Context, string) ([]Past, error) { return past, nil }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.menu("Conversations")
	s.tap("Name the project's parts")
	s.sees("Answer to you")
	s.sees("The journal is full.")
	s.gone("The adviser did not say")
	s.gone("[ Let the lead act on this ]")
}

// The same while the reply comes: two looks that object leave the second one open.
func TestActOnAnOpenObjectionAtOnce(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "Dig a bed.")
	for _, e := range discussed() {
		if e.Exchange.Kind == ExchangeSecondLook && e.Exchange.Result != "" {
			e.Exchange.Result = ResultObjected
		}
		e.Conversation = "c9"
		w.stream <- e
	}
	s.gone("[ Let the lead act on this ]") // the discussion is not over
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true, Facts: Facts{TokensOut: 3}})
	s.sees("They do not agree.")
	s.tap("[ Let the lead act on this ]")
	m := <-w.sent
	<-w.turn
	if m.To != OnlyLead || m.Text != "Act on this advice of Engine Two Swift:\n\nNow it is right." {
		t.Fatalf("sent %q to %q", m.Text, m.To)
	}
	s.ends(w, Event{Kind: Finished})
}

// Where the two do not agree before the work, the user decides with one click. The
// question stands under both columns and is still there in words after a restart.
func TestGoWhoseWay(t *testing.T) {
	const leads, advisers = "Go the lead's way", "Go the adviser's way"
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "Dig a bed.")
	for _, e := range discussed()[:9] { // up to the adviser's answer
		if e.Kind == Exchanged && e.Exchange.Number == 3 && e.Exchange.Result != "" {
			e.Exchange.Result = ResultObjected
		}
		e.Conversation = "c9"
		w.stream <- e
	}
	w.stream <- Event{Kind: Question, QuestionID: "way", Text: "They do not agree before the work. Whose way?",
		Choices: []QuestionChoice{{ID: "lead", Label: leads}, {ID: "adviser", Label: advisers}}}
	s.sees("[ " + advisers + " ]")
	s.order("The old one.", "Whose way?")
	s.gone("[ Let the lead act on this ]")
	s.tap("[ " + advisers + " ]")
	if a := <-w.answers; a != [2]string{"c9", "way=adviser"} {
		t.Fatalf("answered %q", a)
	}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})

	restarted, _ := column(t)
	restarted.main.turn = nil
	past := saved()
	past[1].Pieces = append(past[1].Pieces[:2:2], PastPiece{Question: &PastQuestion{Text: "Whose way?", Answer: advisers}})
	restarted.show("c9", past)
	if got := said(restarted, false); !strings.HasSuffix(got, "Whose way?") {
		t.Fatalf("after a restart:\n%s", got)
	}
}

// The page of the models says what the second one does now.
func TestTheSecondIsAnAdviser(t *testing.T) {
	_, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.sees("[ with the adviser ▾ ]")
	s.menu("Model and effort")
	for _, words := range []string{"A lead and an adviser", "advises the lead before the", "says no to every change it"} {
		s.sees(words)
	}
}

// What follows an exchange that has ended is not written on to its words, also where no
// line of a result stands between them.
func TestWordsAfterAnExchange(t *testing.T) {
	w, tt := column(t)
	for _, e := range append(discussed()[3:6], Event{Kind: Thinking, On: true}, Event{Kind: TextPiece, Text: "I dig."}) {
		w.take(w.main, tt, e)
	}
	if got := said(w, false); got != "2 · To the adviser\nWhich drain?\nI dig." {
		t.Fatalf("%s", got)
	}
}

// Each of the two ends once, however often it has spoken, and no end comes before the
// discussion is over.
func TestOneEndForEach(t *testing.T) {
	w, tt := column(t)
	ends := func() (lead, second int, broke bool) {
		for _, e := range w.main.all() {
			switch {
			case strings.Contains(e.Text, "11 tokens out"):
				lead++
			case strings.Contains(e.Text, "14 tokens out"):
				second++
			case strings.Contains(e.Text, "fell silent") || strings.Contains(e.Text, "broke off"):
				broke = true
			}
		}
		return
	}
	for _, e := range discussed() {
		w.take(w.main, tt, e)
		if lead, second, _ := ends(); lead+second != 0 || tt.ended || w.main.beside.turn.ended {
			t.Fatalf("an end in the middle of the discussion, at %+v", e)
		}
	}
	for range 2 { // one that is told again changes nothing
		w.take(w.main, tt, Event{Kind: Finished, Facts: Facts{TokensOut: 11}})
		w.take(w.main, tt, Event{Kind: Finished, Second: true, Facts: Facts{TokensOut: 14}})
	}
	w.end(w.main, tt)
	if lead, second, broke := ends(); lead != 1 || second != 1 || broke {
		t.Fatalf("%d and %d ends, broke off: %t", lead, second, broke)
	}
}

// The wait for a first word is counted for the one that speaks, from when its turn began.
func TestTheLongWaitIsOfTheOneThatSpeaks(t *testing.T) {
	w, tt := column(t)
	now := time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)
	w.now, tt.since, tt.id = func() time.Time { return now }, now, "t1"
	at := func(after time.Duration, want bool, what string) {
		t.Helper()
		now = now.Add(after)
		if w.longWait() != want {
			t.Errorf("%s: offered %t", what, !want)
		}
	}
	take := func(second bool, kind ExchangeKind, n int, result ExchangeResult) {
		w.take(w.main, tt, Event{Kind: Exchanged, Second: second, Exchange: Exchange{Number: n, Kind: kind, Result: result}})
	}
	take(true, ExchangeGuidance, 1, "")
	at(19*time.Second, false, "the adviser begins")
	at(time.Second, true, "the adviser says nothing for long")
	take(true, ExchangeGuidance, 1, ResultNothingToAdd)
	take(false, ExchangeToAdviser, 2, "")
	at(5*time.Second, false, "the lead has just begun")
	at(15*time.Second, true, "the lead says nothing for long")
	w.take(w.main, tt, Event{Kind: TextPiece, Text: "Which drain?"})
	at(time.Minute, false, "the lead has written")
	take(false, ExchangeToAdviser, 2, ResultAsked)
	take(true, ExchangeAnswer, 3, "")
	w.take(w.main, tt, Event{Kind: TextPiece, Second: true, Text: "The old one."})
	take(true, ExchangeAnswer, 3, ResultAgreed)
	take(false, ExchangeToAdviser, 4, "")
	at(20*time.Second, true, "the lead is silent after it has written before")
	// Once it has done something, sending the message again would do it twice.
	w.take(w.main, tt, Event{Kind: Activity, Title: "Dig", State: ActivityDone})
	take(false, ExchangeToAdviser, 4, ResultWentOn)
	take(true, ExchangeLook, 5, "")
	at(time.Minute, false, "a silent look after work")
}

// The line over the words of an exchange tells what it is known to be, live as after a
// restart, and the line below says why when the adviser says why.
func TestWhyAnAdviserWasNotReached(t *testing.T) {
	w, tt := column(t)
	x := Exchange{Number: 1, Kind: ExchangeGuidance}
	w.take(w.main, tt, Event{Kind: Exchanged, Second: true, Exchange: x})
	x.Result, x.Why = ResultNotReached, "It is signed out"
	w.take(w.main, tt, Event{Kind: Exchanged, Second: true, Exchange: x})
	if got := said(w, true); got != "1 · Guidance for the lead\nIt is signed out. The adviser was not reached. The lead goes on without it." {
		t.Fatalf("%s", got)
	}
}

// The adviser that the user stops ends only when the whole discussion does. Until then it
// is shown as stopped, not as stopping, while the lead goes on.
func TestStoppingTheAdviser(t *testing.T) {
	for name, pause := range map[string]bool{"in its guidance": false, "in a pause": true} {
		w, tt := column(t)
		w.needs.Two.Stop = func(context.Context, string, string, bool) error { return nil }
		take := func(e Event) { e.Turn = "t1"; w.take(w.main, tt, e) }
		guidance := Exchange{Number: 1, Kind: ExchangeGuidance}
		done := guidance
		done.Result = ResultGiven
		take(Event{Kind: Exchanged, Second: true, Exchange: guidance})
		if pause {
			take(Event{Kind: Exchanged, Second: true, Exchange: done})
			take(Event{Kind: Activity, Title: "Dig", State: ActivityStarted})
		}
		w.stopOne(true)
		if !pause {
			if got := w.movingOf(w.main.beside).Word; got != "Stopping" {
				t.Errorf("%s, before it has stopped: %q", name, got)
			}
			done.Result = ResultStopped
			take(Event{Kind: Exchanged, Second: true, Exchange: done})
			take(Event{Kind: Activity, Title: "Dig", State: ActivityStarted})
		}
		adviser, lead := w.movingOf(w.main.beside), w.movingOf(w.main)
		if adviser.Word != "Stopped" || !adviser.Still || adviser.Stop.ID != "" || lead.Word != "Working" || lead.Stop.ID == "" {
			t.Errorf("%s: the adviser %q, still %t; the lead %q %q", name, adviser.Word, adviser.Still, lead.Word, lead.Stop.ID)
		}
	}
}

// While the user is asked, the one that waits says so too.
func TestBothWaitForTheUser(t *testing.T) {
	w, tt := column(t)
	for _, e := range append(discussed()[:9], Event{Kind: Question, QuestionID: "way", Text: "Whose way?", Choices: []QuestionChoice{{ID: "lead", Label: "Go the lead's way"}}}) {
		w.take(w.main, tt, e)
	}
	if got := w.movingOf(w.main.beside).Word; got != "Waiting for your answer" {
		t.Fatalf("the adviser: %q", got)
	}
}
