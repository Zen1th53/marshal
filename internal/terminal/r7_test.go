package terminal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

const pond = "# Dig a pond\n\n## Why\nThe garden is **dry**.\n\n## Steps\n- Mark the edge\n- Dig\n- Line it\n- Fill it\n- Plant reeds\n\n## Check\nNo water is lost."

// A plan is read with its headings and lists before it is approved, and again afterwards.
func TestPlanCard(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c9", QuestionID: "q", Text: "Engine One wants to use ExitPlanMode:", Plan: pond,
		Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No, keep planning", No: true}}}
	s.sees("Engine One has made a plan. Is it to go ahead?")
	s.sees("│ • Mark the edge")
	s.show("PLAN")
	if text := s.glass.text(); strings.Contains(text, "#") || strings.Contains(text, "ExitPlanMode") || strings.Contains(text, "**") {
		t.Fatalf("the plan is raw:\n%s", text)
	}
	s.pass(time.Second)
	s.tap("more lines ]")
	s.sees("No water is lost.")
	s.tap("[ Approve ]")
	s.loses("No water is lost.")
	s.tap("[ Show the plan ]")
	s.sees("No water is lost.")
	s.tap("[ Hide the plan ]")
	s.loses("No water is lost.")
	close(w.stream)
}

// A card that is no plan keeps its signs.
func TestOtherCardsAreNoMarkdown(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 40, func(w *window) {
		w.main.turn = &turn{began: true, cancel: func() {}}
		w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: "Engine One wants to change a.md:\n+ ## Rules\n- **old**", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
	})
	if !strings.Contains(text, "+ ## Rules") || !strings.Contains(text, "- **old**") {
		t.Fatal(text)
	}
}

func TestAskWords(t *testing.T) {
	flat := "Claude Code wants to use ExitPlanMode:\nplan: # Create a.txt ## Why It is missing.\nplanFilePath: /home/me/.claude/plans/x.md"
	for _, c := range [][3]string{
		{flat, "", "Claude Code has made a plan. Is it to go ahead?\nCreate a.txt\nWhy It is missing."},
		{"Claude Code wants to go on with this plan:\nA", "# A", "Claude Code wants to go on with this plan:"},
		{flat, "# A", "Claude Code has made a plan. Is it to go ahead?"},
		{"Claude Code wants to use ToolSearch:\nquery: pond", "", "Claude Code wants to look for the right tool:\nquery: pond"},
		{"Claude Code wants to run this command:\nls", "", "Claude Code wants to run this command:\nls"},
		{"Codex wants to use \"Pond\".", "", "Codex wants to use \"Pond\"."},
	} {
		if text, plan := askWords(c[0], c[1]); text != c[2] || plan != c[1] {
			t.Errorf("%q: %q, %q", c[0], text, plan)
		}
	}
	for title, want := range map[string]string{
		"ToolSearch": "Look for the right tool", "Terminal": "Run a command", "Approve Plan": "Ask you about its plan", "ScheduleWakeup": "Schedule wakeup",
		"Change /home/me/.claude/plans/a-b.md": "Write down its plan", "Change main.go": "Change main.go", "Look in memory: ToolSearch": "Look in memory: ToolSearch",
	} {
		if got := stepWords(title); got != want {
			t.Errorf("%s: %s", title, got)
		}
	}
}

// IDs are never shown, neither before the list of the engines has come nor afterwards.
func TestNamesNotIDs(t *testing.T) {
	w := &window{main: &talk{}}
	if got := w.factsLine(Facts{Engine: "claude", Model: "haiku"}); got != "Claude Code · Haiku" {
		t.Error(got)
	}
	w.engines = []Engine{{ID: "claude", Name: "Claude Code", Models: []Model{{ID: "default", Name: "Default", Stands: "Opus 5.6"}, {ID: "opus", Name: "Opus 5.6"}, {ID: "h", Name: "Haiku 5.5"}}}}
	for model, want := range map[string]string{"claude-opus-5-6": "Opus 5.6", "claude-haiku-5-5-20261001": "Haiku 5.5", "claude-opus-4-1": "Claude Opus 4.1", "h": "Haiku 5.5"} {
		if _, got := w.named("claude", model); got != want {
			t.Errorf("%s: %s", model, got)
		}
	}
	if got := w.stoodFor(Facts{Engine: "claude", Model: "Default"}); got != "Opus 5.6" {
		t.Error(got)
	}
	if got := w.nameOf(Choice{EngineID: "claude", ModelID: "default"}); got != "Claude Code Default, now Opus 5.6" {
		t.Error(got)
	}
	if got := w.journalWords("A turn with claude started."); got != "A turn with Claude Code started." {
		t.Error(got)
	}
	if got := w.journalWords("Work on claude started."); got != "Work on claude started." {
		t.Error(got)
	}
	if a, b := once("Fable weekly Fable weekly"), once("5h limit"); a != "Fable weekly" || b != "5h limit" {
		t.Error(a, b)
	}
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

// Going back changes neither the engine, the model nor the permission mode, also when
// nothing is left in the copy. A new conversation afterwards begins as ever.
func TestGoBackKeepsTheChoice(t *testing.T) {
	w, needs := permitted()
	engines, _, _ := needs.Engines(context.Background())
	e := engines[1]
	to := e.Permissions[len(e.Permissions)-1]
	model := e.Models[len(e.Models)-1]
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		if id == "copy" {
			return nil, nil
		}
		return []Past{{FromUser: true, Text: "Plant beans", Turn: "t1", Choice: Choice{EngineID: e.ID, ModelID: model.ID, Permission: to.ID}}, {Pieces: inOne("Planted.")}}, nil
	}
	needs.CopyConversation = func(context.Context, string, string) (Copied, error) {
		return Copied{ID: "copy", Text: "Plant beans"}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One")
	s.tap("[ Go on with: Name the project's parts ]")
	s.lastHas(e.Name)
	s.tap("[ Actions ]", "  Go back to an earlier message", "  Plant beans")
	s.sees("[ + ] Plant beans")
	s.lastHas(e.Name)
	s.lastHas(to.Name)
	s.tap("[ Send ]")
	m := <-w.sent
	if m.Conversation != "copy" || m.Engine != e.ID || m.Model != model.ID || m.Permission != to.ID {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.sees("Ready")
	s.tap("[ New conversation ]")
	s.lastHas("Engine One")
}

// Of one task only the newest version stands in the lists, and a merge that was mended
// says that the user's own lines may be gone.
func TestVersionsOfATask(t *testing.T) {
	_, needs := joined()
	at := time.Date(2026, 1, 5, 13, 0, 0, 0, time.Local)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "deliver", Name: "Deliver", Ready: true}} },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r3", Task: Task{Title: "Water"}, State: RunFinished, Branch: "b3", Started: at, Dropped: []Dropped{{Path: "greet.go", Lines: []string{"\treturn \"HELLO\""}}}},
				{ID: "r2", Task: Task{Title: "Water"}, State: RunAccepted, Branch: "b2", Started: at.Add(-time.Hour), GoneOn: true, Next: "r3"},
				{ID: "r1", Task: Task{Title: "Water"}, State: RunFinished, Branch: "b1", Started: at.Add(-2 * time.Hour), GoneOn: true, Next: "r3"}}, nil
		},
		Accept: func(context.Context, string) (Delivery, error) { return Delivery{}, nil },
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Deliver")
	s.sees("finished  13:00")
	if text := s.glass.text(); strings.Contains(text, "11:00") || strings.Contains(text, "earlier") {
		t.Fatalf("an earlier version is offered:\n%s", text)
	}
	s.tap("  Water")
	s.sees(`− return "HELLO"`)
	s.sees("[ Merge it into your branch ]")
	s.show("MENDED")
	s.tap("[ Close ]")
	s.menu("Functions")
	s.tap("  All workers", "[ Show 2 earlier versions ]")
	s.sees("earlier version  12:00")
	s.sees("earlier version  11:00")
	if strings.Contains(s.glass.text(), "merged") {
		t.Fatal("an earlier version is called merged")
	}
	s.show("VERSIONS")
	s.tap("earlier version  11:00")
	s.sees("Another worker went on from this work.")
	s.tap("[ Show the newest version ]")
	s.sees("this goes that stands in your branch now")
}

// Findings are read as findings where a reviewer writes them.
func TestFindingsInTheReview(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 30, func(w *window) {
		w.add(w.main, screen.Entry{Kind: screen.Reply, Text: "Finding: medium | a.txt:1 | It is left over.\nFinding: low | b.md:4 | It promises too"})
	})
	if strings.Contains(text, "Finding:") || strings.Contains(text, "|") || !strings.Contains(text, "Medium  a.txt:1\n") || !strings.Contains(text, "It is left over.") {
		t.Fatal(text)
	}
}

// Words that were written with a no go along, whichever No is clicked, and are never lost.
func TestWordsOfANoAreKept(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 2)
	needs.AnswerWith = func(_ context.Context, _, q, choice, words string) error { did <- q + choice + words; return nil }
	ask := func(id string) Event {
		return Event{Kind: Question, Conversation: "c", QuestionID: id, Text: "May I " + id + "?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Not now", No: true}}}
	}
	s := sit(t, needs)
	s.say(w, "dig")
	for range 14 { // so that the card is seen below the page
		w.stream <- Event{Kind: Activity, Conversation: "c", Title: "Look", State: ActivityDone}
	}
	w.stream <- ask("q")
	s.tap("[ Not now, and say why ]")
	s.press("It rains.")
	s.sees("It rains.")
	s.tap("[ Not now ]") // beside the page: it closes
	s.loses("What is it to know?")
	s.tap("[ Not now ]")
	s.did(did, "qnIt rains.")
	w.stream <- ask("r")
	s.sees("May I r?")
	s.tap("[ Not now, and say why ]")
	s.press("Too deep.")
	s.sees("Too deep.")
	s.tap("[ Close ]", "[ Not now, and say why ]")
	s.sees("Too deep.")
	w.stream <- Event{Kind: Answered, QuestionID: "r", Answer: "y"}
	s.sees("✓ Yes")
	s.press("\r")
	s.sees("[ + ] Too deep.")
	close(w.stream)
}

// What Marshal ended itself was not stopped by the user.
func TestEndedByMarshal(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 30, func(w *window) {
		w.put("c", []Past{{FromUser: true, Text: "dig"}, {Stopped: true, EndedByMarshal: true, Facts: Facts{Engine: "claude", Model: "haiku"}}})
	})
	if strings.Contains(text, "Stopped") || !strings.Contains(text, "Marshal ended before this reply was complete.") || !strings.Contains(text, "Claude Code · Haiku") {
		t.Fatal(text)
	}
}

// While the engines are being asked, nothing is said to be missing.
func TestEnginesStillAsked(t *testing.T) {
	_, needs := joined()
	show := func(listing int, setup string) string {
		return frame(needs, 100, 30, func(w *window) {
			w.listing, w.setup = listing, setup
			w.engines = []Engine{{ID: "one", Name: "Engine One"}}
			w.states = []EngineState{{ID: "two", Name: "Engine Two", Usable: true}}
			w.page = &page{kind: enginesPage, show: -1}
		})
	}
	if text := show(1, ""); strings.Count(text, "Its models are still being asked for.") != 2 || strings.Contains(text, "could not") {
		t.Fatal(text)
	}
	if text := show(1, "Installing Engine Two"); strings.Count(text, "Installing Engine Two") < 2 {
		t.Fatal(text)
	}
	if text := show(0, ""); !strings.Contains(text, "It has not told its models.") || !strings.Contains(text, "Its models could not be read.") {
		t.Fatal(text)
	}
	if text := frame(needs, 100, 30, func(w *window) { w.listing = 1 }); !strings.Contains(text, "Looking for the engines") {
		t.Fatal(text)
	}
}

func TestSizesOfRound7(t *testing.T) {
	_, needs := joined()
	long := strings.Repeat("宽 words ", 30)
	plan := pond + "\n" + long + "\n- " + long + "\n```\n" + long + "\n```"
	for _, cols := range []int{1, 9, 23, 30, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able = able
					w.main.turn = &turn{began: true, cancel: func() {}, thought: plan}
					w.keepThought(w.main, w.main.turn)
					w.main.entries[0].Whole = true
					w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: long, Plan: plan, Reason: long, Choices: []QuestionChoice{{ID: "y", Label: long}}})
					w.paint()
					card := &w.main.entries[1]
					card.Whole, card.Rev = true, card.Rev+1
					w.paint()
					card.Answer, card.Rev = long, card.Rev+1
					w.add(w.main, screen.Entry{Kind: screen.Reply, Text: "Finding: high | " + long + " | " + long})
				})
			}
		}
	}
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

// The end of a worker that is not on the screen does not take away a click on an open page.
func TestEndOfOtherWorkTakesNoClick(t *testing.T) {
	_, needs := permitted()
	stream := make(chan Event)
	needs.Work.Functions = func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} }
	needs.Work.Usual = func(string) Choice { return Choice{EngineID: "two", ModelID: "swift"} }
	needs.Work.Build = func(context.Context, Task, Choice) <-chan Event { return stream }
	needs.Work.Runs = func() ([]Run, error) { return nil, nil }
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("a pond")
	s.tap("[ Give it to a worker ]", "[ Back to the conversation ]", "[ Actions ]")
	s.sees("  Help and updates")
	s.pass(time.Second)
	close(stream)
	s.sees("has failed")
	s.click("  Functions")
	s.sees("  All workers")
}
