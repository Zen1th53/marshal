package terminal

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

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

// A running reply of another window is followed: with its question, which that
// window answers, its progress and its Stop. The pieces of an earlier reply stand
// in the order they came.
func TestFollowAndPieces(t *testing.T) {
	_, needs := joined()
	events, stopped := make(chan Event), make(chan string, 1)
	followed := make(chan context.Context, 1)
	needs.StopReply = func(_ context.Context, conversation, turn string) error {
		stopped <- conversation + " " + turn
		return nil
	}
	needs.Follow = func(ctx context.Context, _ string) (<-chan Event, bool) { followed <- ctx; return events, true }
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		if id == "c1" {
			return []Past{{FromUser: true, Text: "Something else"}}, nil
		}
		return []Past{{FromUser: true, Text: "Before"}, {Pieces: []PastPiece{
			{Text: "First words."}, {Activity: &PastActivity{Title: "Change two.txt", State: ActivityFailed}},
			{Question: &PastQuestion{Text: "May I?", Answer: "No, leave it", No: true}}, {Text: "Last words."}}},
			{FromUser: true, Text: "Now", Turn: "shown", Running: true, Choice: Choice{EngineID: "two", ModelID: "swift", Effort: "h"}}}, nil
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
	if c := <-stopped; c != "c2 shown" {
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

// How long a step took, the engine's own list, and why nothing comes just now.
func TestWhatTheEngineTells(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: ToDo, Steps: []ToDoStep{{"Measure", ActivityDone}, {"Dig", ActivityStarted}, {"Fill", 0}}}
	s.sees("To do: 1 of 3 done")
	s.sees("◦ Fill")
	w.stream <- Event{Kind: Activity, Title: "Run dig", State: ActivityStarted}
	w.stream <- Event{Kind: Quiet, Title: "Run dig", Took: 3 * time.Minute}
	s.sees("Nothing printed for 3 min, it may wait for somebody to type: Run dig")
	s.show("QUIET")
	w.stream <- Event{Kind: Activity, Title: "Run dig", State: ActivityDone, Took: 72 * time.Second}
	s.sees("✓ Run dig  1 min 12 s")
	s.loses("Nothing printed")
	w.stream <- Event{Kind: Retry, Text: "The engine is busy and tries again."}
	s.sees("The engine is busy and tries again.")
	w.stream <- Event{Kind: TextPiece, Text: "Dug."}
	s.loses("tries again")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.lastHas("Ready")
	s.sees("To do: 1 of 3 done") // it stays, and nothing is being done any more
	s.sees("◦ Dig")
}

// What an engine thought can be read later, in the place where it came.
func TestThoughtStays(t *testing.T) {
	w, needs := joined()
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Plant beans"}, {Pieces: []PastPiece{{Thought: "Beans like sun."}, {Text: "Planted."}}}}, nil
	}
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Thinking, Conversation: "c9", On: true}
	w.stream <- Event{Kind: Thinking, On: true, Text: "Where is "}
	w.stream <- Event{Kind: Thinking, On: true, Text: "it wet?"}
	s.sees("Thinking")
	s.sees("Where is it wet?")
	w.stream <- Event{Kind: TextPiece, Text: "By the wall."}
	s.sees("By the wall.")
	s.loses("Where is it wet?")
	s.tap("[ Show it ]")
	s.sees("Where is it wet?")
	s.tap("[ Hide it ]")
	s.loses("Where is it wet?")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.tap("[ New conversation ]", "[ Go on with: Name the project's parts ]", "[ Show it ]")
	s.sees("Beans like sun.")
}

// A step whose better title comes late is one step, also beside one with the same title.
func TestStepsGoByTheirID(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	step := func(id, title string, state ActivityState) {
		w.stream <- Event{Kind: Activity, Conversation: "c9", StepID: id, Title: title, State: state}
	}
	step("a", "Run a command", ActivityStarted)
	step("b", "Run a command", ActivityStarted)
	step("b", "Run ls -la", ActivityStarted)
	step("a", "Run make", ActivityFailed)
	s.sees("Run ls -la")
	s.sees("Run make")
	s.loses("Run a command")
	step("b", "Run ls -la", ActivityDone)
	w.stream <- Event{Kind: Finished}
	close(w.stream)
}

// A table stands in columns, without its bars, at every width.
func TestTable(t *testing.T) {
	want := strings.Join([]string{
		"Here:",
		"",
		"Animal            Legs  Where",
		"────────────────  ────  ─────",
		"Dog                  4   a|b",
		"猫                   4",
		"A bird (bird.md)     2  x | y",
		"After.",
	}, "\n")
	if got := screen.Words("Here:\n\n"+animals+"\nAfter.", 80); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	for width := 2; width < 60; width++ {
		text := screen.Words(animals, width)
		for _, row := range strings.Split(text, "\n") {
			if n := uniseg.StringWidth(row); n > width {
				t.Fatalf("at %d a row takes %d: %q", width, n, row)
			}
		}
	}
	if narrow := screen.Words(animals, 14); !strings.Contains(narrow, "Animal: Dog\nLegs: 4") {
		t.Errorf("narrow:\n%s", narrow)
	}
	for _, plain := range []string{"```\n| a | b |\n|---|---|\n```", "| a | b |", "a | b\nc | d", "| a | b |\n|---|"} {
		if got := screen.Words(plain, 80); strings.Contains(got, "─") {
			t.Errorf("%q became a table:\n%s", plain, got)
		}
	}
	t.Logf("\n%s", screen.Words(animals, 27))
}

// It is so in a reply too, while it is coming, and its links can be pressed.
func TestTableInAReply(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "Count the legs")
	w.stream <- Event{Kind: TextPiece, Text: "| Animal | Legs |\n|---|---|\n| [Dog](https://example.org/dog) | 4 |\n"}
	s.sees("Animal")
	s.loses("|")
	w.stream <- Event{Kind: TextPiece, Text: "| Human | 2 |\n"}
	s.sees("Human")
	s.show("A TABLE")
	s.ends(w, Event{Kind: Finished})
	s.tap("Dog (https")
	if a := <-w.browser; a != "https://example.org/dog" {
		t.Fatalf("opened %q", a)
	}
}

func TestHelpers(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Helpers, Steps: []ToDoStep{{"Look for stones", ActivityStarted}, {"Fetch the spade", ActivityDone}}}
	s.sees("Helpers: 1 of 2 done")
	s.sees("• Look for stones")
	w.stream <- Event{Kind: Helpers}
	s.loses("Helpers")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
}

// A reply can be copied, its details opened with what a command printed, and a
// word in it found.
func TestRepliesCopyDetailsFind(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "count them")
	w.stream <- Event{Kind: Activity, Title: "Run wc", State: ActivityStarted}
	w.stream <- Event{Kind: Activity, Title: "Run wc", State: ActivityStarted, Output: "one"}
	w.stream <- Event{Kind: Activity, Title: "Run wc", State: ActivityFailed, Output: "one\ntwo\nthree\nfour\nfive\n"}
	s.sees("[ Show 2 more lines ]")
	s.loses("    two")
	w.stream <- Event{Kind: TextPiece, Text: "There are **five** beds."}
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one", TokensOut: 50, Took: 2 * time.Second}}
	close(w.stream)
	s.sees("[ Details ]")
	s.show("A REPLY WITH BUTTONS")
	s.tap("[ Show 2 more lines ]")
	s.sees("    two")
	s.tap("[ Copy ]")
	s.wrote("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("There are **five** beds.")) + "\a")
	s.tap("[ Details ]")
	s.sees("What it did")
	s.show("DETAILS")
	s.tap("[ Write your message again ]")
	s.sees("[ + ] count them")
	s.tap("[ Actions ]", "  Find in this conversation")
	s.press("BEDS")
	s.sees("Marshal  14:02")
	s.show("FIND")
	s.tap("  There are **five** beds.")
	s.loses("Find in this")
}

// A step shows what it changed after a click, also in an earlier reply.
func TestStepShowsItsChange(t *testing.T) {
	_, needs := joined()
	frame(needs, 100, 40, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "Before"}, {Pieces: []PastPiece{{Activity: &PastActivity{Title: "Change a.md", State: ActivityDone, Change: "- old\n+ new\n+ more"}}}}})
		w.paint()
		if text := frameWords(w); !strings.Contains(text, "[ Show the change, +2 −1 ]") || strings.Contains(text, "+ new") {
			t.Fatal(text)
		}
		e := &w.main.entries[1]
		e.Whole, e.Rev = true, e.Rev+1
		if row := painted(w, 0, " new"); !strings.Contains(row, "\x1b[32m") {
			t.Errorf("%q", row)
		}
		if !strings.Contains(frameWords(w), "[ Hide the change ]") {
			t.Error(frameWords(w))
		}
	})
}

// The engine's list is there after a restart too. A long one opens by a click.
func TestListStays(t *testing.T) {
	_, needs := joined()
	steps := []ToDoStep{{"Read", ActivityDone}, {"Write", ActivityDone}, {"Check", ActivityStarted}}
	past := func(steps []ToDoStep) []Past {
		return []Past{{FromUser: true, Text: "todo"}, {Pieces: inOne("All done."), Steps: steps, Facts: Facts{Engine: "one", Model: "large"}}}
	}
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return past(append(slices.Clone(steps), ToDoStep{"Four", 0}, ToDoStep{"Five", 0}, ToDoStep{"Six", 0}, ToDoStep{"Seven", 0})), nil
	}
	text := frame(needs, 100, 30, func(w *window) { w.show("c2", past(steps)) })
	if !strings.Contains(text, "To do: 2 of 3 done") || !strings.Contains(text, "✓ Write") || !strings.Contains(text, "◦ Check") {
		t.Fatal(text)
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("To do: 2 of 7 done")
	s.loses("◦ Seven")
	s.tap("[ Show the list ]")
	s.sees("◦ Seven")
	s.tap("[ Hide the list ]")
	s.loses("◦ Seven")
}
