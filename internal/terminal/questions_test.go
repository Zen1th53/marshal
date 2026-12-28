package terminal

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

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

// An answer that begins with "No" is none where another one is the no, whose words name it.
func TestSkipIsTheNo(t *testing.T) {
	choices := []QuestionChoice{{Label: "Yes — New words"}, {Label: "No — The same words"}, {Label: "Skip this question", No: true}}
	var labels []string
	for _, b := range answerButtons(1, choices, true) {
		labels = append(labels, b.Label)
	}
	if got := strings.Join(labels, "|"); got != "Yes — New words|No — The same words|Skip this question|Skip this question, and say why" {
		t.Error(got)
	}
	if saysNo(choices, 1) || saysNo([]QuestionChoice{{Label: "No — The same words"}}, 0) || !saysNo([]QuestionChoice{{Label: "No, never"}}, 0) {
		t.Error("the wrong one says no")
	}
}

// Why an engine asks stands above what it wants to change, so it is seen while the card is
// folded.
func TestReasonIsNotFolded(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 40, func(w *window) {
		w.main.turn = &turn{began: true}
		w.question(w.main, w.main.turn, Event{Kind: Question, QuestionID: "q", Reason: "The date is wrong.",
			Text: "Engine One wants to change a.go:\n" + strings.Repeat("+ line\n", 30), Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
	})
	if at := strings.Index(text, "The date is wrong."); at < 0 || at > strings.Index(text, "+ line") || !strings.Contains(text, "more lines ]") {
		t.Fatal(text)
	}
}

// The last line tells how long a question waits, counted from when it was asked.
func TestHowLongAQuestionWaits(t *testing.T) {
	now := time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)
	for ago, want := range map[time.Duration]string{0: "answer", 59 * time.Second: "answer", 3*time.Minute + 5*time.Second: "answer, 3 min",
		65 * time.Minute: "answer, 1 h 5 min", -time.Hour: "answer", -1: "answer"} {
		_, needs := joined()
		text := frame(needs, 100, 30, func(w *window) {
			w.now = func() time.Time { return now }
			w.main.turn = &turn{began: true, cancel: func() {}}
			at := now.Add(-ago)
			if ago == -1 {
				at = time.Time{} // nobody knows it
			}
			w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: "Here?", At: at, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
		})
		rows := strings.Split(text, "\n")
		if last := rows[len(rows)-1]; !strings.HasSuffix(last, "Waiting for your "+want) {
			t.Fatalf("%v: %q", ago, last)
		}
	}
}

// Where an engine keeps its own files is not shown.
func TestOwnFilesOfEngines(t *testing.T) {
	notes := "../../.gemini/antigravity-cli/brain/0000-aa/walkthrough.md"
	for in, want := range map[string]string{
		"Change " + brainPlan: "Write down its plan",
		"Read " + brainPlan:   "Read its plan",
		"Change " + notes:     "Write down its notes",
		"Read " + strings.Replace(notes, "walkthrough", "explanation", 1): "Read its notes",
		"Read /home/me/.claude/plans/x-y.md":                              "Read its plan",
		"Change /home/me/brain/walkthrough.md":                            "Change /home/me/brain/walkthrough.md",
		"Change a.md, /home/me/.claude/plans/x.md":                        "Change a.md, /home/me/.claude/plans/x.md",
	} {
		if got := stepWords(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	text, _ := askWords("Antigravity wants to change "+brainPlan+":\n+ # Goal", "")
	if text != "Antigravity wants to change its own plan:\n+ # Goal" || !showsChange(text) {
		t.Error(text)
	}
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
	w.stream <- Event{Kind: Answered, QuestionID: "q", Answer: "n"} // a conversation tells it before the engine hears it
	w.stream <- Event{Kind: Activity, Title: "Change two.txt", State: ActivityFailed}
	s.sees("– Change two.txt  declined")
	w.stream <- Event{Kind: TextPiece, Text: "I left it."}
	s.sees("I left it.")
	w.stream <- Event{Kind: Activity, Title: "Read three.txt", State: ActivityFailed}
	s.sees("✗ Read three.txt") // a failure of its own stays one
	w.stream <- Event{Kind: Question, QuestionID: "q2", Text: "Then this?", Choices: []QuestionChoice{{ID: "n", Label: "Nor this", No: true}}}
	s.sees("[ Nor this ]")
	s.pass(time.Second)
	s.click("[ Nor this ]")
	<-w.answers
	w.stream <- Event{Kind: Answered, QuestionID: "q2", Answer: "n"}
	w.stream <- Event{Kind: Failed, Text: "You said no, and it stopped there."}
	close(w.stream)
	s.sees("You said no, and it stopped there.")
	s.sees("[ Conversations ]")
	if strings.Contains(s.glass.text(), "! You") {
		t.Fatal("a no was shown as a failure")
	}
	s.show("AFTER A NO")
}

// A no that did not arrive and is then given in another window counts for what is under way then.
func TestNoGivenAgainElsewhere(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "hello")
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "Change two.txt?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No, leave it", No: true}}}
	s.tap("[ No, leave it ]")
	<-w.answers
	w.stream <- Event{Kind: Answered, QuestionID: "q"}
	s.sees("[ No, leave it ]")
	w.stream <- Event{Kind: Activity, StepID: "two", Title: "Change two.txt", State: ActivityStarted}
	w.stream <- Event{Kind: Answered, QuestionID: "q", Answer: "n"}
	w.stream <- Event{Kind: Activity, StepID: "two", Title: "Change two.txt", State: ActivityFailed}
	s.sees("– Change two.txt  declined")
	close(w.stream)
}

// Why an engine asks stands on the card as its own words, and a reply that failed for
// want of a sign-in has the button for it.
func TestReasonAndSignIn(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 4)
	needs.SignInAt = func(_ context.Context, at SignInPlace) <-chan StepLine {
		did <- at.Engine + "/" + at.Account
		out := make(chan StepLine, 1)
		out <- StepLine{Line: "You are signed in.", Done: true}
		close(out)
		return out
	}
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c9", QuestionID: "q", Text: "May I dig?", Reason: "The bed is dry.", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.sees("The engine says why: “The bed is dry.”")
	s.tap("[ Yes ]")
	s.show("REASON")
	w.stream <- Event{Kind: Failed, Text: "Nobody is signed in.", SignIn: &SignInPlace{Engine: "two", Account: "a2"}}
	close(w.stream)
	s.tap("[ Sign in to Engine Two ]")
	s.did(did, "two/a2")
	s.sees("You are signed in.")
	s.tap("[ Write your message again ]")
	s.sees("[ + ] dig")
}

// A long question leaves some rows to the conversation, and is whole itself also when messages
// and a list wait under it and the window is low. A click still shows all of it.
func TestLongQuestionLeavesRoom(t *testing.T) {
	change := "It wants to change a.md:"
	for i := range 40 {
		change += fmt.Sprintf("\n+ line %d", i)
	}
	for _, rows := range []int{36, 30, 24} {
		for waiting := range 3 {
			_, needs := joined()
			g := newGlass(100, rows)
			w := newWindow(needs, device.Attach(strings.NewReader(""), g, 100, rows))
			w.ctx, w.cols, w.rows = context.Background(), 100, rows
			k, one := w.main, &turn{cancel: func() {}}
			k.turn = one
			w.add(k, screen.Entry{Kind: screen.You, Text: "Please edit it"})
			w.take(k, one, Event{Kind: TextPiece, Text: strings.Repeat("What was said before.\n\n", 20)})
			if waiting > 0 {
				w.take(k, one, Event{Kind: ToDo, Steps: []ToDoStep{{Text: "Read it"}, {Text: "Change it"}}})
			}
			w.take(k, one, Event{Kind: Question, QuestionID: "q", Text: change, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}}})
			for range waiting {
				w.queue.Add("", Message{Text: strings.Repeat("Then the other page. ", 40)})
			}
			w.paint()
			text := g.text()
			before, card, found := strings.Cut(text, "┌ Question")
			if !found || !strings.Contains(card, "[ Yes ]") || !strings.Contains(card, "+ line 1") || strings.Count(card, "[ Take it out ]") != waiting {
				t.Errorf("%d rows, %d waiting: something is missing\n%s", rows, waiting, text)
			} else if left := strings.Count(before, "\n") - 2; left < 5 && (rows > 24 || waiting == 0) {
				t.Errorf("%d rows, %d waiting: %d rows of the conversation are left\n%s", rows, waiting, left, text)
			}
			w.act(k.asking().All.ID)
			if w.paint(); !strings.Contains(g.text(), "+ line 39") {
				t.Errorf("%d rows, %d waiting: a click does not show the rest\n%s", rows, waiting, g.text())
			}
			w.device.Close()
		}
	}
}

// A no can carry words.
func TestNoWithWords(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 1)
	needs.AnswerWith = func(_ context.Context, c, q, choice, words string) error { did <- c + q + choice + words; return nil }
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c", QuestionID: "q", Text: "May I?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Not now", No: true}}}
	s.tap("[ Not now, and say why ]")
	s.press("It rains.")
	s.sees("It rains.")
	s.press("\r")
	s.did(did, "cqnIt rains.")
	s.sees("→ Not now")
	close(w.stream)
}

// What goes is red and what comes is green, on the card of a change and on no other one.
func TestChangeHasItsColours(t *testing.T) {
	_, needs := joined()
	const red, green = "\x1b[31m", "\x1b[32m"
	ask := func(text string) func(*window) {
		return func(w *window) {
			w.main.turn = &turn{began: true, cancel: func() {}}
			w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: text, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
		}
	}
	long := strings.Repeat("a long line ", 12) + "its end"
	frame(needs, 100, 40, func(w *window) {
		ask("Codex wants to change a.md, b.md:\na.md\n  same\n- - old rule\n+ " + long + "\nb.md\n+")(w)
		for text, want := range map[string]string{"- - old rule": red, "+ a long line": green, "its end": green} {
			if row := painted(w, 0, text); !strings.Contains(row, want) {
				t.Errorf("%q: %q", text, row)
			}
		}
		if row := painted(w, 0, "  same"); strings.Contains(row, red) || strings.Contains(row, green) {
			t.Errorf("%q", row)
		}
	})
	frame(needs, 100, 40, func(w *window) {
		ask("Codex wants to run this command:\nprintf '\n- a\n+ b'")(w)
		if row := painted(w, 0, "- a"); strings.Contains(row, red) {
			t.Errorf("a command: %q", row)
		}
	})
}

func TestAnswerWinsBeforeRejectedClickReturns(t *testing.T) {
	w := newWindow(Needs{AnswerIn: func(context.Context, string, string, string) error {
		return context.Canceled
	}}, nil)
	w.ctx = context.Background()
	k := w.main
	k.turn = &turn{}
	w.question(k, k.turn, Event{QuestionID: "q", Text: "Go ahead?", Choices: []QuestionChoice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No", No: true}}})
	key := k.asking().Key
	w.answerQuestion(key, 1, "")
	w.take(k, k.turn, Event{Kind: Answered, QuestionID: "q", Answer: "yes"})
	(<-w.posts)()
	if card := k.entry(key); card.Answer != "Yes" || card.No || k.turn.no || k.asking() != nil {
		t.Fatalf("winning answer lost: %+v", card)
	}
}
