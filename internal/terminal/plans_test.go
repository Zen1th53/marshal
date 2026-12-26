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

// An engine that tells no limits says so in one sentence. Without that, nothing untrue is
// promised.
func TestLimitsThatAreNotTold(t *testing.T) {
	for _, why := range []string{"Antigravity does not tell its limits.", ""} {
		_, needs := joined()
		asked := make(chan string, 8)
		needs.LimitList = func(context.Context) ([]Limit, error) { asked <- "limits"; return nil, nil }
		needs.EngineStates = func(context.Context) ([]EngineState, error) {
			asked <- "states"
			return []EngineState{{ID: "antigravity", Name: "Antigravity", Usable: true, Sentence: "Ready.", NoLimits: why}, {ID: "codex", Name: "Codex", Sentence: "Not installed.", NoLimits: "Not asked yet."}}, nil
		}
		s := sit(t, needs)
		s.tap("[ Actions ]", "  Engines and limits")
		s.did(asked, "limits")
		s.did(asked, "states")
		if s.sees("Ready."); why == "" {
			s.sees("No engine has told its limits. Some tell them")
			continue
		}
		s.sees(why)
		if text := s.glass.text(); strings.Contains(text, "never do") || strings.Contains(text, "Not asked yet") {
			t.Fatal(text)
		}
	}
}

// A model that is chosen while the first reply is coming is kept as soon as the conversation
// has an ID, so the page shows it too.
func TestModelChosenInTheFirstReply(t *testing.T) {
	w, needs, chosen, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.post(func(w *window) { w.choose(Choice{EngineID: "one", ModelID: "small"}) }) // in a list that is open beside
	s.lastHas("Engine One Small")
	select {
	case c := <-chosen:
		t.Fatalf("told without a conversation: %+v", c)
	default:
	}
	w.stream <- Event{Kind: TextPiece, Conversation: "c1", Text: "Yes."}
	if c := <-chosen; c.conversation != "c1" || c.lead.ModelID != "small" {
		t.Fatalf("told %+v", c)
	}
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
}

// What the page chooses for a conversation that is open here counts for the next message
// from here, also when it comes while something is being changed.
func TestModelOfThePage(t *testing.T) {
	w, needs, _, _ := two()
	news := make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.Follow = func(context.Context, string) (<-chan Event, bool) { return nil, false }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Before", Choice: Choice{EngineID: "one", ModelID: "large"}}, {Pieces: inOne("Yes.")}}, nil
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("Yes.")
	s.lastHas("Engine One Large")
	hold := make(chan bool)
	s.post(func(w *window) { w.change("", func() (func(), error) { <-hold; return func() {}, nil }) })
	news <- News{Conversation: "c1", Kind: PairChanged, Lead: Choice{EngineID: "one", ModelID: "small"}}
	time.Sleep(20 * time.Millisecond) // it is heard while the change is on its way
	close(hold)
	s.lastHas("Engine One Small")
	if m := s.say(w, "next"); m.Engine != "one" || m.Model != "small" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished})
}
