package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

func (s *seat) loses(what string) {
	s.t.Helper()
	s.until("lose "+what, func() bool { return !strings.Contains(s.glass.text(), what) })
}

// go to a page of the Actions menu.
func (s *seat) menu(entry string) {
	s.t.Helper()
	s.pass(time.Second)
	s.click("[ Actions ]")
	s.sees("  Help and updates")
	s.pass(time.Second)
	s.click("  " + entry)
	s.pass(time.Second)
}

// The button Stop stops at once, whatever page is open, however long that is.
func TestStopWithAPageOpen(t *testing.T) {
	for _, open := range []string{"[ Actions ]", "[ + ]"} {
		w, needs := newWorld("../../internal/terminal")
		s := sit(t, needs)
		s.sees("Engine One")
		s.press("go")
		s.sees("go")
		s.pass(time.Second)
		s.click("[ Send ]")
		<-w.sent
		ctx := <-w.turn
		s.sees("[ Stop ]")
		s.pass(time.Second)
		s.click(open)
		s.sees("[ Close ]")
		s.click("[ Stop ]") // no time has passed since the page came
		<-ctx.Done()
		s.loses("[ Close ]")
		w.stream <- Event{Kind: Finished, Stopped: true, Facts: Facts{Engine: "one", Model: "large", Took: time.Second}}
		close(w.stream)
		s.sees("Engine One · Large · 1.0 s")
		s.sees("Ready")
		if n := strings.Count(s.glass.text(), "Stopped"); n != 1 {
			t.Fatalf("Stopped stands there %d times", n)
		}
	}
}

// One mark says what is chosen; the keys have another one, only after a key.
func TestOneMarkForWhatIsChosen(t *testing.T) {
	_, needs := newWorld("garden")
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.pass(time.Second)
	s.click("[ Model and effort ]")
	s.sees("● Large")
	s.pass(time.Second)
	s.click("Swift")
	s.sees("● Swift")
	s.sees("● high")
	if n := strings.Count(s.glass.text(), "●"); n != 2 || strings.Contains(s.glass.text(), "›") || strings.Contains(s.glass.all.String(), "\x1b[7m") {
		t.Fatalf("more than one mark for the model and one for the effort:\n%s", s.glass.text())
	}
	s.press("\x1b[B")
	s.sees("›")
}

func TestOneNameForAModel(t *testing.T) {
	w := &window{main: &talk{}, engines: []Engine{{ID: "codex", Name: "Codex", Models: []Model{
		{ID: "gpt-5.6-luna", Name: "5.6 Luna"}, {ID: "gpt-6-luna", Name: "6 Luna"}}}}}
	for _, model := range []string{"gpt-6-luna", "GPT 6 Luna", "6 Luna"} {
		if got := w.factsLine(Facts{Engine: "codex", Model: model}); got != "Codex · 6 Luna" {
			t.Errorf("%s: %s", model, got)
		}
	}
	if got := w.factsLine(Facts{Engine: "Codex", Model: "GPT 5.6 Luna"}); got != "Codex · 5.6 Luna" {
		t.Error(got)
	}
	if got := w.factsLine(Facts{Engine: "other", Model: "GPT 7"}); got != "other · GPT 7" {
		t.Error(got)
	}
}

// A link is read as words; a click on a page opens it.
func TestLinks(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "hello")
	w.stream <- Event{Kind: TextPiece, Text: "Created [hello.txt](/home/me/hello.txt), see [the docs](https://example.org/a)."}
	s.sees("Created hello.txt, see the docs (https://example.org/a).")
	s.pass(time.Second)
	s.click("the docs")
	if a := <-w.browser; a != "https://example.org/a" {
		t.Fatalf("browser %q", a)
	}
	s.sees("The page is at https://example.org/a")
	close(w.stream)
	s.sees("Ready")
}

// After a no the reply goes on, and nothing is shown as failed because of it.
func TestNoIsNoFailure(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "hello")
	w.stream <- Event{Kind: Activity, Title: "Change two.txt", State: ActivityStarted}
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "Change two.txt?",
		Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No, leave it", No: true}}}
	s.sees("[ No, leave it ]")
	s.pass(time.Second)
	s.click("[ No, leave it ]")
	<-w.answers
	w.stream <- Event{Kind: Activity, Title: "Change two.txt", State: ActivityFailed}
	s.sees("– Change two.txt")
	w.stream <- Event{Kind: TextPiece, Text: "I left it."}
	s.sees("I left it.")
	w.stream <- Event{Kind: Activity, Title: "Read three.txt", State: ActivityFailed}
	s.sees("✗ Read three.txt") // a failure of its own stays one
	w.stream <- Event{Kind: Question, QuestionID: "q2", Text: "Then this?", Choices: []QuestionChoice{{ID: "n", Label: "Nor this", No: true}}}
	s.sees("[ Nor this ]")
	s.pass(time.Second)
	s.click("[ Nor this ]")
	<-w.answers
	w.stream <- Event{Kind: Failed, Text: "You said no, and it stopped there."}
	close(w.stream)
	s.sees("You said no, and it stopped there.")
	s.sees("[ Conversations ]")
	if strings.Contains(s.glass.text(), "! You") {
		t.Fatal("a no was shown as a failure")
	}
	s.show("AFTER A NO")
}

// A running reply of another window is followed: with its question, which that
// window answers, its progress and its Stop. The pieces of an earlier reply stand
// in the order they came.
func TestFollowAndPieces(t *testing.T) {
	_, needs := joined()
	events, stopped := make(chan Event), make(chan string, 1)
	followed := make(chan context.Context, 1)
	needs.ProgressInReply = true
	needs.StopReply = func(_ context.Context, conversation string) error { stopped <- conversation; return nil }
	needs.Follow = func(ctx context.Context, _ string) (<-chan Event, bool) { followed <- ctx; return events, true }
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		if id == "c1" {
			return []Past{{FromUser: true, Text: "Something else"}}, nil
		}
		return []Past{{FromUser: true, Text: "Before"}, {Pieces: []PastPiece{
			{Text: "First words."}, {Activity: &PastActivity{Title: "Change two.txt", State: ActivityFailed}},
			{Question: &PastQuestion{Text: "May I?", Answer: "No, leave it", No: true}}, {Text: "Last words."}}},
			{FromUser: true, Text: "Now", Running: true, Choice: Choice{EngineID: "two", ModelID: "swift", Effort: "h"}}}, nil
	}
	s := sit(t, needs)
	open := func(title string) {
		s.pass(time.Second)
		s.menu("Conversations")
		s.sees(title)
		s.pass(time.Second)
		s.click(title)
	}
	open("Fix the date")
	s.sees("Now")
	text := s.glass.text()
	at := 0
	for _, want := range []string{"First words.", "– Change two.txt", "May I?", "→ No, leave it", "Last words.", "▌ Now"} {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("%q is not there or not in its place:\n%s", want, text)
		}
		at += i
	}
	s.show("AN EARLIER REPLY IN ITS ORDER")
	s.sees("Engine Two Swift Thorough") // what it was held with
	events <- Event{Kind: Progress, Text: "Installing the adapter…"}
	s.sees("Installing the adapter…")
	s.head.Progress("Another window installs")
	events <- Event{Kind: Context, Used: 50, Size: 200}
	s.sees("context 25%")
	if strings.Contains(s.glass.text(), "Another window") {
		t.Fatal("a line that is not of this reply was shown")
	}
	ask := Event{Kind: Question, QuestionID: "q", Text: "Which one?", Choices: []QuestionChoice{{ID: "a", Label: "Red"}, {ID: "b", Label: "Blue"}}}
	events <- ask
	s.sees("[ Red ]")
	events <- Event{Kind: Answered, QuestionID: "q", Answer: "a"}
	s.sees("✓ Red")
	events <- Event{Kind: Answered, QuestionID: "q"} // it did not arrive
	s.sees("[ Red ]")
	ask.Answer = "b"
	events <- ask
	s.sees("✓ Blue")
	if strings.Count(s.glass.text(), "Which one?") != 1 {
		t.Fatal("the question stands there twice")
	}
	s.pass(time.Second)
	s.click("[ Stop ]")
	if c := <-stopped; c != "c2" {
		t.Fatalf("stopped %q", c)
	}
	events <- Event{Kind: Finished, Stopped: true}
	close(events)
	<-followed
	s.sees("Ready")
	s.sees("Stopped")

	events = make(chan Event)
	open("Fix the date")
	ctx := <-followed
	s.sees("Working")
	open("Name the project")
	s.sees("Something else")
	<-ctx.Done() // it is left, not stopped
	s.sees("Engine One Large Thorough")
	if len(stopped) > 0 {
		t.Fatal("leaving stopped the reply")
	}
	close(events)
}

func TestMemoriesOneByOne(t *testing.T) {
	_, needs := joined()
	chosen := make(chan string, 2)
	choices := []QuestionChoice{{ID: "keep", Label: "Keep it"}, {ID: "drop", Label: "Forget it"}}
	needs.Memory = Memory{
		Waiting: func() ([]Candidate, error) {
			return []Candidate{{ID: "1", Title: "Deploy on Mondays", Body: "The team said so.", Kind: "decision", Choices: choices},
				{ID: "2", Title: "Tabs, not spaces", Choices: choices}}, nil
		},
		ChooseSeen: func(id, choice string, _ time.Time) error { chosen <- id + choice; return nil },
	}
	s := sit(t, needs)
	s.sees("Remember this decision? 1 of 2")
	s.show("A MEMORY WAITS")
	s.pass(time.Second)
	s.click("[ Keep it ]")
	s.sees("Tabs, not spaces")
	s.loses("Deploy on Mondays")
	s.pass(time.Second)
	s.click("[ Forget it ]")
	s.loses("Remember this")
	if a, b := <-chosen, <-chosen; a+b != "1keep2drop" && a+b != "2drop1keep" {
		t.Fatalf("chose %s %s", a, b)
	}
}
