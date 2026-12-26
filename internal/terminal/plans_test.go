package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

const brainPlan = "/home/me/.gemini/antigravity-cli/brain/0000-aa/implementation_plan.md"

// A plan that an engine wrote into a file of its own is read on its card, and approved or
// changed there by a click.
func TestPlanToApprove(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 1)
	needs.AnswerWith = func(_ context.Context, _, q, choice, words string) error { did <- q + choice + words; return nil }
	needs.AnswerIn = func(_ context.Context, _, q, choice string) error { did <- q + choice; return nil }
	s := sit(t, needs)
	s.say(w, "dig")
	ask := func(id string) {
		w.stream <- Event{Kind: Question, Conversation: "c", QuestionID: id, Text: "Antigravity wants to go on with this plan:\nDig a pond", Plan: pond,
			Choices: []QuestionChoice{{ID: "y", Label: "Approve"}, {ID: "n", Label: "Change it", No: true}}}
	}
	w.stream <- Event{Kind: Activity, Title: "Change " + brainPlan, State: ActivityDone}
	ask("q")
	s.sees("[ Approve ]  [ Change it ]")
	s.sees("✓ Write down its plan")
	if text := s.glass.text(); strings.Contains(text, ".gemini") || strings.Contains(text, "say why") || !strings.Contains(text, "• Line it") {
		t.Fatal(text)
	}
	s.tap("[ Change it ]")
	s.sees("What is to be different?")
	s.press("Make it round.")
	s.sees("Make it round.")
	s.tap("[ Send ]")
	s.did(did, "qnMake it round.")
	s.sees("→ Change it")
	ask("r") // the changed plan
	s.tap("[ Approve ]")
	s.did(did, "ry")
	s.sees("✓ Approve")
	close(w.stream)
}

func TestPlanButtons(t *testing.T) {
	names := func(words bool, choices ...QuestionChoice) string {
		var labels []string
		for _, b := range planButtons(1, planChoices(choices), words) {
			if strings.HasPrefix(b.ID, answerWords) {
				b.Label += " (words)"
			}
			labels = append(labels, b.Label)
		}
		return strings.Join(labels, "|")
	}
	yes, no, change := QuestionChoice{Label: "Yes"}, QuestionChoice{Label: "No, keep planning"}, QuestionChoice{Label: "Change it", No: true}
	for got, want := range map[string]string{
		names(true, yes, no): "Approve|No, keep planning|Change it (words)",
		names(true, yes, QuestionChoice{Label: "Yes, and ask less"}, no): "Yes|Yes, and ask less|No, keep planning|Change it (words)",
		names(true, yes, change):  "Approve|Change it (words)",
		names(false, yes, change): "Approve|Change it",
	} {
		if got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}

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
