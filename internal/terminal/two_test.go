package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
)

type told struct {
	conversation string
	lead, second Choice
}

// two is a user who can choose a second model.
func two() (*world, Needs, chan told, chan string) {
	w, needs := permitted()
	chosen, stopped := make(chan told, 8), make(chan string, 8)
	needs.Two = Two{
		Choose: func(_ context.Context, id string, lead, second Choice) error {
			chosen <- told{id, lead, second}
			return nil
		},
		Stop: func(_ context.Context, id, turn string, second bool) error {
			which := "lead"
			if second {
				which = "second"
			}
			stopped <- id + " " + turn + " " + which
			return nil
		},
	}
	return w, needs, chosen, stopped
}

func (s *seat) add() {
	s.t.Helper()
	s.menu("Model and effort")
	s.tap("[ Add a second model ]", "Swift")
	s.sees("The second: Engine Two Swift")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sees("[ with the adviser ▾ ]")
}

func (s *seat) order(first, then string) {
	s.t.Helper()
	text := s.glass.text()
	if a, b := strings.Index(text, first), strings.Index(text, then); a < 0 || b < a {
		s.t.Fatalf("%q does not stand before %q:\n%s", first, then, text)
	}
}

var swift = Choice{EngineID: "two", ModelID: "swift", Effort: "high"}

// Both answer at once, each under its name, whatever comes first; then the lead gets the
// advice by a click.
func TestTwoModels(t *testing.T) {
	w, needs, chosen, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.menu("Model and effort")
	s.tap("[ Add a second model ]")
	s.sees("choose it below")
	s.show("ADD")
	s.tap("Swift")
	s.sees("The second: Engine Two Swift")
	s.show("TWO ON THE PAGE")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.lastHas("+ Engine Two Swift")
	s.show("TWO, NOTHING SAID")

	m := s.say(w, "Where to dig?")
	if m.Second.EngineID != "two" || m.Second.ModelID != "swift" || m.To != Both {
		t.Fatalf("sent %+v", m)
	}
	w.stream <- Event{Kind: TextPiece, Second: true, Conversation: "c9", Turn: "pair", Text: "By the "}
	w.stream <- Event{Kind: TextPiece, Text: "At the "}
	w.stream <- Event{Kind: TextPiece, Second: true, Text: "fence."}
	w.stream <- Event{Kind: Activity, Title: "Read a.md", State: ActivityStarted}
	w.stream <- Event{Kind: Question, Second: true, QuestionID: "no", Text: "May I dig?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	w.stream <- Event{Kind: PermissionChanged, Second: true, Permission: "full"}
	w.stream <- Event{Kind: TextPiece, Text: "gate."}
	s.sees("gate.")
	s.sees("By the fence.")
	s.sees("[ Stop this one ]")
	s.show("BOTH STREAM")
	s.order("Engine One Large · the lead", "At the")
	s.order("gate.", "Engine Two Swift · the second")
	if text := s.glass.text(); strings.Contains(text, "May I dig?") || strings.Contains(text, "Waiting for your answer") {
		t.Fatalf("the second asks:\n%s", text)
	}

	// The question of the lead stands under both replies.
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "Dig now?", Choices: []QuestionChoice{{ID: "y", Label: "Yes, dig"}}}
	s.sees("Dig now?")
	s.order("By the fence.", "Dig now?")
	s.tap("[ Yes, dig ]")
	if a := <-w.answers; a != [2]string{"c9", "q=y"} {
		t.Fatalf("answered %q", a)
	}
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one", Model: "large", TokensOut: 7}}
	s.sees("7 tokens out")
	w.stream <- Event{Kind: TextPiece, Second: true, Text: " Or not."}
	s.sees("By the fence. Or not.") // it goes on after the end of the lead
	w.stream <- Event{Kind: Finished, Second: true, Facts: Facts{TokensOut: 9}}
	s.sees("Engine Two · Swift · 9 tokens out")
	close(w.stream)
	s.lastHas("Ready")
	s.show("BOTH ENDED")

	w.stream = make(chan Event)
	s.tap("[ Let the lead act on this ]")
	m = <-w.sent
	<-w.turn
	if m.To != OnlyLead || m.Text != "Act on this advice of Engine Two Swift:\n\nBy the fence. Or not." || m.Conversation != "c9" {
		t.Fatalf("sent %+v", m)
	}
	s.loses("[ Let the lead act on this ]")
	s.ends(w, Event{Kind: TextPiece, Text: "I dig."}, Event{Kind: Finished})
	select {
	case c := <-chosen:
		t.Fatalf("a conversation without an ID was told %+v", c)
	default:
	}
}

// The recipient stays selected across sends, including messages that wait.
func TestWhoAnswers(t *testing.T) {
	w, needs, _, _ := two()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "garden.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	needs.Project = func(context.Context) Project { return Project{"garden", folder} }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.tap("[ + ]", "Name a file")
	s.sees("A file of this project")
	s.tap("  garden.md")
	s.sees("@garden.md")
	s.tap("[ with the adviser ▾ ]", "[ only Swift ]")
	s.sees("[ only Swift ▾ ]")
	if m := s.say(w, "first"); m.To != OnlySecond || m.Text != "@garden.md first" || len(m.Files) != 1 {
		t.Fatalf("sent %+v", m)
	}
	s.sees("[ only Swift ▾ ]")
	w.stream <- Event{Kind: TextPiece, Second: true, Conversation: "c9", Text: "Hm."}
	s.sees("Hm.")
	// One that waits keeps whom it is for.
	s.press("second")
	s.tap("[ only Swift ▾ ]", "[ only Large ]", "[ Later ]")
	s.sees("[ only Large ▾ ]")
	s.sees("Waits for the end")
	old := w.stream
	old <- Event{Kind: Finished, Second: true}
	w.stream = make(chan Event)
	close(old)
	m := <-w.sent
	<-w.turn
	if m.Text != "second" || m.To != OnlyLead || m.Second.EngineID != "two" {
		t.Fatalf("sent %+v", m)
	}
	text := s.glass.text()
	if strings.Contains(text, "broke off") || strings.Contains(text, "fell silent") || strings.Contains(text, "Stopped") {
		t.Fatal(text)
	}
	s.ends(w, Event{Kind: Finished})
	if text := s.glass.text(); strings.Contains(text, "broke off") || strings.Contains(text, "fell silent") {
		t.Fatal(text)
	}
}

// One that fails does not stop the other, nor what waits, and a click goes on with one.
func TestOneFallsSilent(t *testing.T) {
	for _, second := range []bool{true, false} {
		w, needs, chosen, _ := two()
		s := sit(t, needs)
		s.sees("Engine One Large")
		s.add()
		s.say(w, "first")
		w.stream <- Event{Kind: Failed, Second: second, Conversation: "c9", Text: "Its limit is used up."}
		silent, button := "Engine One Large fell silent.", "[ Go on with Engine Two Swift only ]"
		if second {
			silent, button = "Engine Two Swift fell silent.", "[ Go on with Engine One Large only ]"
		}
		s.sees(silent)
		w.stream <- Event{Kind: TextPiece, Second: !second, Text: "I go on."}
		s.sees("I go on.")
		s.show("ONE FELL SILENT")
		s.press("next")
		s.tap("[ Later ]")
		s.sees("Waits for the end")
		s.tap(button)
		c := <-chosen
		if c.conversation != "c9" || c.second != (Choice{}) || (c.lead.EngineID == "one") != second {
			t.Fatalf("chose %+v", c)
		}
		s.loses(" ▾ ]")
		s.loses("[ Go on with")
		old := w.stream
		old <- Event{Kind: Finished, Second: !second}
		w.stream = make(chan Event)
		close(old)
		m := <-w.sent // it is no failure of the whole
		<-w.turn
		if m.Second != (Choice{}) || m.To != Both || m.Text != "next" {
			t.Fatalf("sent %+v", m)
		}
		if !second && (m.Engine != "two" || m.Permission != "read") {
			t.Fatalf("the second leads with %+v", m)
		}
		s.ends(w, Event{Kind: Finished})
		s.sees("Marshal")
	}
}

// The stream that ends without a word of one of them says so of that one.
func TestOneWithoutAnEnd(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "first")
	s.ends(w, Event{Kind: TextPiece, Text: "Yes."}, Event{Kind: Finished})
	s.sees("Engine Two Swift fell silent.")
	if text := s.glass.text(); strings.Contains(text, "Engine One Large fell") || strings.Count(text, "broke off") != 1 {
		t.Fatal(text)
	}
}

func TestStopOneAndBoth(t *testing.T) {
	w, needs, _, stopped := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "first")
	w.stream <- Event{Kind: TextPiece, Conversation: "c9", Turn: "displayed", Text: "Lead."}
	w.stream <- Event{Kind: TextPiece, Second: true, Text: "Advice."}
	s.sees("Advice.")
	s.sees("Writing")
	s.pass(time.Second)
	// The lower one is that of the second.
	s.until("press the lower Stop", func() bool {
		second := false
		for y, row := range strings.Split(s.glass.text(), "\n") {
			if strings.Contains(row, "· the second") {
				second = true
			}
			if at := strings.Index(row, "[ Stop this one ]"); at >= 0 && second {
				x := len([]rune(row[:at])) + 4
				click := "\x1b[<0;" + numbered("", x) + ";" + numbered("", y+1)
				s.press(click + "M" + click + "m")
				return true
			}
		}
		return false
	})
	s.did(stopped, "c9 displayed second")
	s.sees("Stopping")
	w.stream <- Event{Kind: Finished, Second: true, Stopped: true}
	s.sees("Stopped · Engine Two · Swift")
	w.stream <- Event{Kind: TextPiece, Text: " And on."}
	s.sees("Lead. And on.")
	s.tap("[ Stop ]")
	s.lastHas("Stopping")
	s.ends(w, Event{Kind: Finished, Stopped: true})
	s.sees("Stopped · Engine One · Large")

	// Both at once; the one that had ended is not called stopped.
	ctx := make(chan context.Context, 1)
	w.stream = make(chan Event)
	s.press("again")
	s.tap("[ Send ]")
	<-w.sent
	ctx <- <-w.turn
	w.stream <- Event{Kind: TextPiece, Text: "Third."}
	w.stream <- Event{Kind: Finished, Facts: Facts{TokensOut: 3}}
	s.sees("3 tokens out")
	s.tap("[ Stop ]")
	<-(<-ctx).Done()
	close(w.stream)
	s.lastHas("Ready")
	s.show("STOPPED")
	text := s.glass.text()
	text = text[strings.LastIndex(text, "Third."):]
	if strings.Count(text, "Stopped") != 1 || strings.Contains(text, "fell silent") {
		t.Fatal(text)
	}
}

// The second leads after a click, in the mode of its own engine; the first engine gets
// the mode back that the user had chosen for it.
func TestSwap(t *testing.T) {
	w, needs, chosen, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.pick("Plan Mode", "● Plan Mode")
	s.add()
	m := s.say(w, "first")
	if m.Permission != "plan" {
		t.Fatalf("sent %+v", m)
	}
	w.stream <- Event{Kind: TextPiece, Second: true, Conversation: "c9", Text: "Advice."}
	w.stream <- Event{Kind: Finished, Second: true}
	s.tap("[ Swap ]")
	s.sees("The lead is still at work.")
	s.ends(w, Event{Kind: Finished})
	s.tap("[ Swap ]")
	c := <-chosen
	if c.lead.EngineID != "two" || c.lead.Permission != "read" || c.second.EngineID != "one" || c.second.Permission != "" {
		t.Fatalf("chose %+v", c)
	}
	s.lastHas("Engine Two Swift")
	s.lastHas("Read Only · + Engine One Large")
	s.loses("[ Let the lead act on this ]")
	w.stream = make(chan Event)
	m = s.say(w, "next")
	if m.Engine != "two" || m.Permission != "read" || m.Second.EngineID != "one" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
	s.menu("Model and effort")
	s.tap("[ Swap ]")
	if c := <-chosen; c.lead.EngineID != "one" || c.lead.Permission != "plan" {
		t.Fatalf("chose %+v", c)
	}
	s.tap("[ Remove ]")
	if c := <-chosen; c.second != (Choice{}) {
		t.Fatalf("chose %+v", c)
	}
	s.loses("Two models answer")
	s.loses(" ▾ ]")
}

// The effort is chosen for each, and the two are never the same model.
func TestEffortOfEach(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.menu("Model and effort")
	s.tap("[ Add a second model ]")
	s.sees("the lead")
	s.tap("  Large")
	s.sees("choose it below")
	s.tap("  Small")
	s.sees("The second: Engine One Small")
	s.tap("The second: ")
	s.sees("Below you choose the second.")
	s.tap("  Swift", "  Quick")
	s.sees("The second: Engine Two Swift Quick")
	s.tap("The lead: ")
	s.sees("Below you choose the lead.")
	s.tap("  Quick")
	s.sees("The lead: Engine One Large Quick")
	s.sees("The second: Engine Two Swift Quick")
	s.tap("  Thorough")
	s.sees("The lead: Engine One Large Thorough")
	s.tap("The second: ")
	s.sees("Below you choose the second.")
	s.tap("  Small", "The lead: ")
	s.sees("Below you choose the lead.")
	s.show("THE LEAD ON THE PAGE")
	s.tap("  Small") // it is the second already
	s.sees("The lead: Engine One Large")
	s.tap("  Swift")
	s.sees("The lead: Engine Two Swift")
	s.sees("The second: Engine One Small")
	s.tap("  Quick", "The second: ", "  Large")
	s.sees("The second: Engine One Large Thorough")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	m := s.say(w, "first")
	if m.Engine != "two" || m.Effort != "l" || m.Second != (Choice{EngineID: "one", ModelID: "large", Effort: "h"}) {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
}

// What waits stays when one has failed and the other was stopped: nobody has answered.
func TestNobodyHasAnswered(t *testing.T) {
	for _, second := range []bool{true, false} {
		w, needs, _, _ := two()
		s := sit(t, needs)
		s.sees("Engine One Large")
		s.add()
		s.say(w, "first")
		w.stream <- Event{Kind: TextPiece, Second: true, Conversation: "c9", Text: "Hm."}
		s.press("next")
		s.tap("[ Later ]")
		s.sees("Waits for the end")
		s.ends(w, Event{Kind: Failed, Second: second, Text: "It broke."}, Event{Kind: Finished, Second: !second, Stopped: true})
		s.sees("Not sent yet")
		time.Sleep(20 * time.Millisecond)
		select {
		case m := <-w.sent:
			t.Fatalf("sent %+v", m)
		default:
		}
	}
}

// A window that comes later names those who answer, also when others are chosen by now,
// and a change of the lead takes back "only" for the message in the box.
func TestWhoAnswersARunningReply(t *testing.T) {
	_, needs, _, _ := two()
	lead := Choice{EngineID: "one", ModelID: "large"}
	past := []Past{{FromUser: true, Text: "Before", Choice: swift, Running: true, Asked: lead, AskedSecond: swift}}
	text := frame(needs, 100, 30, func(w *window) {
		w.engines, _, _ = needs.Engines(context.Background())
		w.show("c2", past)
		events := make(chan Event)
		close(events)
		w.goOn(standing{past: past, events: events, cancel: func() {}})
		w.take(w.main, w.main.turn, Event{Kind: TextPiece, Second: true, Text: "I go on."})
	})
	if !strings.Contains(text, "Engine One Large · the lead") || !strings.Contains(text, "Engine Two Swift · the second") || strings.Contains(text, "Who answers") {
		t.Fatal(text)
	}
	frame(needs, 100, 30, func(w *window) {
		w.engines, w.choice, _ = needs.Engines(context.Background())
		w.second, w.who = swift, OnlyLead
		w.swap()
		if w.present().EngineID != "two" || w.who != Both {
			t.Fatalf("%+v answers, %q", w.present(), w.who)
		}
	})
}

func pastOfTwo() []Past {
	lead := Choice{EngineID: "one", ModelID: "large", Effort: "high", Permission: "plan"}
	return []Past{{FromUser: true, Text: "Before", Choice: lead, Second: swift},
		{BySecond: true, By: swift, Pieces: inOne("Old advice."), Facts: Facts{Engine: "two", Model: "swift"}},
		{By: lead, Failure: "It broke."}}
}

// After a restart both are there again, in their order, with the buttons of the last reply.
func TestTwoAfterARestart(t *testing.T) {
	_, needs, _, _ := two()
	text := frame(needs, 100, 40, func(w *window) {
		w.engines, _, _ = needs.Engines(context.Background())
		w.show("c2", pastOfTwo())
	})
	for _, want := range []string{"Engine One Large · the lead", "Engine Two Swift · the second", "[ Let the lead act on this ]", "[ Swap ]",
		"Engine One Large fell silent.", "[ Go on with Engine Two Swift only ]", "+ Engine Two Swift", "[ with the adviser ▾ ]", "Plan Mode"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing:\n%s", want, text)
		}
	}
	if strings.Index(text, "It broke.") > strings.Index(text, "Old advice.") {
		t.Errorf("the lead does not come first:\n%s", text)
	}
	text = frame(needs, 100, 40, func(w *window) {
		w.engines, _, _ = needs.Engines(context.Background())
		w.show("c2", append(pastOfTwo(), Past{FromUser: true, Text: "Now"}))
	})
	if !strings.Contains(text, "· the second") || strings.Contains(text, "[ Swap ]") || strings.Contains(text, "[ Go on with") || strings.Contains(text, "Who answers") {
		t.Errorf("one model is chosen now:\n%s", text)
	}
}

// When neither of the two has answered, there is none to go on with alone.
func TestNeitherHasAnswered(t *testing.T) {
	_, needs, _, _ := two()
	for _, both := range []bool{true, false} {
		past := pastOfTwo()
		if both {
			past[1].Failure = "It broke, too."
		}
		text := frame(needs, 100, 40, func(w *window) {
			w.engines, _, _ = needs.Engines(context.Background())
			w.show("c2", past)
		})
		if !strings.Contains(text, "Engine One Large fell silent.") || strings.Contains(text, "[ Go on with") == both {
			t.Errorf("both failed: %t\n%s", both, text)
		}
	}
}

// A reply of both that comes in another window, and a choice made there.
func TestTwoInAnotherWindow(t *testing.T) {
	w, needs, chosen, _ := two()
	events, news := make(chan Event), make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	var over atomic.Bool
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		if over.Load() {
			return []Past{{FromUser: true, Text: "Before", Choice: Choice{EngineID: "one", ModelID: "large"}, Second: swift},
				{By: Choice{EngineID: "one", ModelID: "large"}, Pieces: inOne("Lead.")}, {By: swift, BySecond: true, Pieces: inOne("Advice.")}}, nil
		}
		return []Past{{FromUser: true, Text: "Before", Choice: Choice{EngineID: "one", ModelID: "large"}, Second: swift, Running: true}}, nil
	}
	needs.Follow = func(context.Context, string) (<-chan Event, bool) { return events, !over.Load() }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.menu("Conversations")
	s.tap("Name the project's parts")
	events <- Event{Kind: TextPiece, Second: true, Text: "Advice."}
	events <- Event{Kind: TextPiece, Text: "Lead."}
	s.sees("Lead.")
	s.sees("Advice.")
	s.order("Lead.", "Engine Two Swift · the second")
	events <- Event{Kind: Finished, Second: true}
	events <- Event{Kind: Finished}
	s.sees("[ Swap ]")
	over.Store(true)
	close(events)
	s.lastHas("Ready")
	news <- News{Conversation: "c1", Kind: PairChanged, Lead: Choice{EngineID: "two", ModelID: "swift", Permission: "ask"}, Second: Choice{EngineID: "one", ModelID: "small"}}
	s.lastHas("On Request · + Engine One Small")
	news <- News{Conversation: "c1", Kind: PairChanged, Lead: Choice{EngineID: "two", ModelID: "swift", Permission: "ask"}}
	s.loses(" ▾ ]")
	m := s.say(w, "next")
	if m.Engine != "two" || m.Permission != "ask" || m.Second != (Choice{}) {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished})
	select {
	case c := <-chosen:
		t.Fatalf("what was heard is told back: %+v", c)
	default:
	}
}

// A choice that cannot be kept is not lost: the message carries it.
func TestPairThatCannotBeKept(t *testing.T) {
	w, needs, _, _ := two()
	needs.Two.Choose = func(context.Context, string, Choice, Choice) error { return errors.New("no") }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})
	s.menu("Model and effort")
	s.tap("[ Add a second model ]", "Swift")
	s.sees("The choice could not be kept yet.")
	s.tap("[ Close ]")
	w.stream = make(chan Event)
	if m := s.say(w, "next"); m.Second.EngineID != "two" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
}

// What another window chooses while a choice of this one is on its way counts after it.
func TestLastWordOfTwoWindows(t *testing.T) {
	w, needs, _, _ := two()
	news, hold := make(chan News), make(chan struct{})
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.Two.Choose = func(context.Context, string, Choice, Choice) error { <-hold; return nil }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "first", Choice: Choice{EngineID: "one", ModelID: "large"}}, {Pieces: inOne("Yes.")}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})
	s.add()
	news <- News{Conversation: "c9", Kind: PairChanged, Lead: Choice{EngineID: "one", ModelID: "large"}, Second: Choice{EngineID: "one", ModelID: "small"}}
	time.Sleep(20 * time.Millisecond)
	s.lastHas("+ Engine Two Swift")
	close(hold)
	s.lastHas("+ Engine One Small")
}

// With one model there is no new word but the button on the page of the models, and
// without the need not even that.
func TestOneModelStaysAsItWas(t *testing.T) {
	_, with, _, _ := two()
	without := with
	without.Two = Two{}
	how := func(page bool) func(*window) {
		return func(w *window) {
			w.now = func() time.Time { return time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local) }
			w.engines, w.choice, _ = with.Engines(context.Background())
			w.show("c2", []Past{{FromUser: true, Text: "Before"}, {Pieces: inOne("After."), Facts: Facts{Engine: "one", Model: "large"}}})
			if page {
				w.page = &page0
			}
		}
	}
	if a, b := frame(with, 100, 30, how(false)), frame(without, 100, 30, how(false)); a != b {
		t.Fatalf("the conversation differs:\n%s\n%s", a, b)
	}
	if a := frame(with, 100, 30, how(true)); !strings.Contains(a, "[ Add a second model ]") {
		t.Fatal(a)
	}
	if a := frame(with, 44, 30, how(true)); !strings.Contains(a, "[ Add a second model ]") {
		t.Fatal(a)
	}
	if a := frame(without, 100, 30, how(true)); strings.Contains(a, "second") {
		t.Fatal(a)
	}
}

var page0 = page{kind: enginesPage, show: -1}

// The last line has both, also where there is little room.
func TestBothInTheLastLine(t *testing.T) {
	_, needs, _, _ := two()
	for cols, want := range map[int]string{120: "+ Engine Two Swift", 80: "+ Engine Two", 60: "+ Swift"} {
		text := frame(needs, cols, 30, func(w *window) {
			w.engines, w.choice, _ = needs.Engines(context.Background())
			w.second = swift
		})
		rows := strings.Split(text, "\n")
		if last := rows[len(rows)-1]; !strings.Contains(last, "Engine One") || !strings.Contains(last, want) {
			t.Errorf("%d: %q", cols, last)
		}
	}
}

// A change that the second's own reading mode refused did not go wrong. What really failed
// stays failed: a command of the second, and a change of the lead.
func TestReadingModeDeclines(t *testing.T) {
	_, needs, _, _ := two()
	steps := []PastActivity{{Title: "Change a.go", State: ActivityFailed, Output: "It only reads."}, {Title: "Run make check", State: ActivityFailed}}
	is := func(name, text string) {
		t.Helper()
		lead, second, _ := strings.Cut(text, "· the second")
		if !strings.Contains(lead, "✗ Change a.go") || !strings.Contains(second, "– Change a.go  declined") ||
			strings.Contains(second, "It only reads.") || !strings.Contains(second, "✗ Run make check") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
	is("opened again", frame(needs, 100, 40, func(w *window) {
		w.engines, _, _ = needs.Engines(context.Background())
		past := pastOfTwo()[:1]
		did := []PastPiece{{Activity: &steps[0]}, {Activity: &steps[1]}, {Text: "Done."}}
		w.show("c2", append(past, Past{By: past[0].Choice, Pieces: did}, Past{BySecond: true, By: swift, Pieces: did}))
	}))
	is("as it comes", frame(needs, 100, 40, func(w *window) {
		w.engines, w.choice, _ = needs.Engines(context.Background())
		w.second = swift
		tt := &turn{cancel: func() {}, since: w.now()}
		w.main.turn = tt
		w.asks(w.main, tt, w.present(), w.second, Both)
		for _, second := range []bool{false, true} {
			for _, a := range steps {
				w.take(w.main, tt, Event{Kind: Activity, Second: second, StepID: a.Title, Title: a.Title, State: ActivityStarted})
				w.take(w.main, tt, Event{Kind: Activity, Second: second, StepID: a.Title, Title: a.Title, State: a.State, Output: a.Output})
			}
		}
	}))
}

// What Marshal has declined for the second is not shown as an error.
func TestDeclinedStep(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Activity: &PastActivity{Title: "Change a.go", State: ActivityRefused, Took: 2 * time.Second}}, {Text: "I may not."}}}})
	})
	if !strings.Contains(text, "– Change a.go  declined") {
		t.Fatal(text)
	}
}

// A reply of the second that broke off is no advice to act on, and can be sent again.
func TestBrokenAdvice(t *testing.T) {
	_, needs, _, _ := two()
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	broken := map[string]Past{"cut off": {CutOff: true}, "ended": {EndedByMarshal: true}, "failed": {Failure: "It broke."}}
	for name, p := range broken {
		p.BySecond, p.By, p.Turn, p.Pieces, p.Facts = true, swift, "t", inOne("Half of it"), Facts{Engine: "two", Model: "swift"}
		past := pastOfTwo()[:1]
		past = append(past, p, Past{By: past[0].Choice, Pieces: inOne("Yes.")})
		text := frame(needs, 100, 40, func(w *window) {
			w.engines, _, _ = needs.Engines(context.Background())
			w.show("c2", past)
		})
		if strings.Contains(text, "Let the lead act") || strings.Contains(text, "[ Send it again ]") != p.CutOff {
			t.Errorf("%s:\n%s", name, text)
		}
		if strings.Contains(text, "Engine Two Swift fell silent. Engine One Large has answered.") != (p.Failure != "") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
}

// The line about the one that fell silent says what the other one does.
func TestTheOtherGoesOn(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "first")
	w.stream <- Event{Kind: Failed, Second: true, Conversation: "c9", Text: "It broke."}
	s.sees("Engine Two Swift fell silent. Engine One Large goes on.")
	s.ends(w, Event{Kind: TextPiece, Text: "Yes."}, Event{Kind: Finished})
	s.sees("Engine Two Swift fell silent. Engine One Large has answered.")
}

// Before an engine that nothing keeps from changing files is added as the second, the list
// says so under its name.
func TestSecondThatCanWrite(t *testing.T) {
	_, needs, _, _ := two()
	list := needs.Engines
	const warning = "Nothing keeps this engine from changing files."
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, c, err := list(ctx)
		for i := range all {
			if all[i].ID == "two" {
				all[i].AsSecond = warning
			}
		}
		return all, c, err
	}
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.menu("Model and effort")
	s.sees("Swift")
	if text := s.glass.text(); strings.Contains(text, warning) {
		t.Fatalf("it is no matter of the lead:\n%s", text)
	}
	s.tap("[ Add a second model ]")
	s.sees(warning)
	if text := s.glass.text(); strings.Contains(text, "changes nothing") {
		t.Fatal(text)
	}
	s.tap("Swift")
	s.sees("The second: Engine Two Swift")
	s.sees(warning)
	s.post(func(w *window) {
		w.engines[0].NotSecond, w.engines[0].AsSecond = true, "Engine One cannot advise only."
	})
	s.tap("[ Swap ]") // the lead would become the second
	s.sees("Engine One cannot advise only.")
	s.sees("The lead: Engine One Large")
}

func TestLiveColumns(t *testing.T) {
	_, needs, _, _ := two()
	g := newGlass(120, 26)
	w := newWindow(needs, device.Attach(strings.NewReader(""), g, 120, 26))
	defer w.device.Close()
	w.ctx = context.Background()
	w.now = func() time.Time { return time.Date(2026, 1, 5, 14, 2, 15, 0, time.Local) }
	w.engines, w.choice, _ = needs.Engines(w.ctx)
	w.main.conversation = "c9"
	draw := func(name string, cols int) string {
		t.Helper()
		w.happened(device.Event{Kind: device.Resized, Cols: cols, Rows: 26}, true)
		w.screen.Whole()
		w.paint()
		text := g.text()
		if name != "" {
			t.Logf("SCREEN %s\n%s\nENDSCREEN", name, text)
		}
		if strings.Contains(text, "Who answers:") {
			t.Fatal(text)
		}
		return text
	}
	if text := draw("one", 120); strings.Contains(text, "▾") {
		t.Fatal(text)
	}
	w.second = swift
	if text := draw("idle", 120); !strings.Contains(text, "[ with the adviser ▾ ] [ Send ]") {
		t.Fatal(text)
	}
	for _, key := range []device.Kind{device.Menu, device.Down, device.Enter} {
		w.happened(device.Event{Kind: key}, true)
		w.paint()
	}
	if text := draw("open", 120); !strings.Contains(text, "[ only Large ] [ only Swift ]") {
		t.Fatal(text)
	}
	for _, key := range []device.Kind{device.Right, device.Right, device.Enter} { // past the discussion
		w.happened(device.Event{Kind: key}, true)
	}
	if w.who != OnlyLead || w.choosing {
		t.Fatal("recipient was not selected")
	}
	w.who = Both
	tt := &turn{cancel: func() {}, since: w.now().Add(-15 * time.Second)}
	tt.you = w.addYou(w.main, "Where should we put the new path?", nil, "14:02")
	w.main.turn = tt
	w.asks(w.main, tt, w.present(), w.second, Both)
	for _, e := range []Event{
		{Kind: Activity, Title: "Read the garden plan", State: ActivityDone},
		{Kind: Activity, Second: true, Title: "Check the slope", State: ActivityDone},
		{Kind: TextPiece, Second: true, Text: "Keep clear of the fence. Water collects there after heavy rain."},
		{Kind: TextPiece, Text: "Start at the gate and follow the wall to the pond."},
	} {
		w.take(w.main, tt, e)
	}
	check := func(name string, cols int, wide bool) {
		t.Helper()
		text := draw(name, cols)
		x, y, lead := g.find("▌ Engine One Large · the lead")
		a, b, second := g.find("▌ Engine Two Swift · the second")
		if !lead || !second || wide && (y != b || a <= x) || !wide && (b <= y || a != x) || !strings.Contains(text, "Start at the gate") || !strings.Contains(text, "Keep clear") {
			t.Fatal(text)
		}
	}
	check("wide", 120, true)
	check("narrow", 72, false)
	check("", 109, false)
	check("", 110, true)
	w.take(w.main, tt, Event{Kind: Finished, Second: true, Facts: Facts{TokensOut: 14}})
	check("", 120, true)
	x, y, ok := g.find("[ Copy ]")
	if !ok || x < 60 || !strings.HasPrefix(w.frame.At(x-1, y-1), copyReply) {
		t.Fatal(g.text())
	}
	w.take(w.main, tt, Event{Kind: Finished, Facts: Facts{TokensOut: 11}})
	check("", 110, true)
	w.end(w.main, tt)
	check("finished", 120, true)
	check("", 109, false)

	// The shorter reply and its Stop stay visible, even after the other fills the screen.
	tt = &turn{cancel: func() {}, since: w.now()}
	tt.you = w.addYou(w.main, "And then?", nil, "14:03")
	w.main.turn = tt
	w.asks(w.main, tt, w.present(), w.second, Both)
	w.take(w.main, tt, Event{Kind: TextPiece, Second: true, Turn: "later", Text: "Check the drainage."})
	w.take(w.main, tt, Event{Kind: TextPiece, Text: strings.Repeat("Follow the wall.\n", 40)})
	if text := draw("", 120); strings.Count(text, "[ Stop this one ]") != 2 || !strings.Contains(text, "Check the drainage.") {
		t.Fatal(text)
	}
	w.screen.Scroll(100)
	if text := draw("", 120); !strings.Contains(text, "Where should we put") || !strings.Contains(text, "Newest") {
		t.Fatal(text)
	}
}

func TestSavedColumns(t *testing.T) {
	_, needs, _, _ := two()
	lead := Choice{EngineID: "one", ModelID: "large"}
	text := frame(needs, 110, 40, func(w *window) {
		w.engines, _, _ = needs.Engines(context.Background())
		w.show("c2", []Past{
			{FromUser: true, Text: "Where?", Choice: lead, Second: swift},
			{By: swift, BySecond: true, Pieces: inOne("By the fence."), Facts: Facts{TokensOut: 14}},
			{By: lead, Pieces: inOne("At the gate."), Facts: Facts{TokensOut: 11}},
			{FromUser: true, Text: "When?", Choice: lead, Second: swift},
			{By: lead, Pieces: inOne("At dawn.")},
			{By: swift, BySecond: true, Pieces: inOne("At noon.")},
		})
	})
	for _, pair := range [][2]string{{"At the gate.", "By the fence."}, {"11 tokens out", "14 tokens out"}, {"At dawn.", "At noon."}} {
		left, right := strings.Index(text, pair[0]), strings.Index(text, pair[1])
		if left < 0 || right <= left || strings.Contains(text[left:right], "\n") {
			t.Fatalf("expected %q side by side:\n%s", pair, text)
		}
	}
}
