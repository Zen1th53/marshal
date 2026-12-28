package marshal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// Questions wherever an engine can ask one: both windows show it, and it goes from both when
// it is answered or when the engine takes it back.

const threeParts = `{"title":"Shop","parts":[{"id":"start","name":"Start","files":["main.js"]},` +
	`{"id":"screens","name":"Screens","files":["screens/"]},{"id":"lists","name":"Lists","files":["lists/"]}]}`

// asksAt lets the engine ask in the reply to each message with these words. The question ends with the
// click, or, when it is told so, without one. Then says is the rest of the reply.
func (w *wood) asksAt(words, says string) (takeBack func()) {
	w.Helper()
	back := make(chan struct{}, 1)
	name := "own-" + words[:4]
	answers := w.heard.answers(name)
	w.heard.mu.Lock()
	defer w.heard.mu.Unlock()
	before := w.heard.plays
	w.heard.plays = func(m engines.Message) <-chan engines.Event {
		// A message can also tell of the work and the conversations before it, with their words.
		if !strings.HasPrefix(m.Text, words) && !strings.HasSuffix(m.Text, words) && !(strings.HasPrefix(m.Text, "You do one task") && strings.Contains(m.Text, words)) {
			if before != nil {
				return before(m)
			}
			return nil
		}
		out := make(chan engines.Event)
		go func() {
			defer close(out)
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: name, Text: "Which way for " + words + "?",
				Choices: []engines.Choice{{ID: "left", Label: "Left"}, {ID: "right", Label: "Right"}}}}
			select {
			case choice := <-answers:
				out <- engines.Event{Kind: engines.KindThinking, Thinking: engines.Thinking{On: true, Text: "It is " + choice}}
			case <-back:
				out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: name, Withdrawn: true}}
			}
			out <- engines.Event{Kind: engines.KindText, Text: says}
			out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Played"}}
		}()
		return out
	}
	return func() { back <- struct{}{} }
}

// answers takes the clicks on the question with that name.
func (l *listening) answers(name string) <-chan string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clicks == nil {
		l.clicks = map[string]chan string{}
	}
	l.clicks[name] = make(chan string, 1)
	return l.clicks[name]
}

func (l *listening) Answer(s engines.Session, question, choice string) *engines.Failure {
	l.mu.Lock()
	to := l.clicks[question]
	l.mu.Unlock()
	if to == nil {
		return l.engineBranch.Answer(s, question, choice)
	}
	to <- choice
	return nil
}

// drawingAsks is the question under a map that is being drawn.
func drawingAsks(f frame) (id, choice string) {
	var d struct {
		Places struct {
			Map struct {
				Drawing *struct {
					Question *struct {
						ID      string
						Choices []struct{ ID string }
					}
				}
			}
		}
	}
	if json.Unmarshal([]byte(f.raw), &d) != nil || d.Places.Map.Drawing == nil || d.Places.Map.Drawing.Question == nil {
		return "", ""
	}
	return d.Places.Map.Drawing.Question.ID, d.Places.Map.Drawing.Question.Choices[0].ID
}

func TestQuestionIsTakenBack(t *testing.T) {
	const study = "Divide this software project"
	w := plant(t, tangled)
	backs := map[string]func(){}
	for words, says := range map[string]string{study: threeParts, "Talk about it": "Well.", "Work on it": "Done."} {
		backs[words] = w.asksAt(words, says)
	}
	window := w.r.needsOfTerminal(nil)
	soonTrue(t, "the engine in the terminal", func() bool {
		all, _, err := window.Engines(t.Context())
		return err == nil && len(all) == 1 && !all[0].Coming
	})
	for _, c := range []struct {
		name, words string
		stream      func() <-chan terminal.Event
		open        func(frame) bool // on the page
		answer      func(terminal.Event) error
	}{
		{"a conversation", "Talk about it", func() <-chan terminal.Event {
			return window.Send(t.Context(), terminal.Message{Text: "Talk about it"})
		}, nil, func(e terminal.Event) error {
			return window.AnswerIn(t.Context(), e.Conversation, e.QuestionID, "left")
		}},
		{"a worker", "Work on it", func() <-chan terminal.Event {
			return window.Work.Build(t.Context(), terminal.Task{Title: "Work on it", Do: "Work on it"}, terminal.Choice{})
		}, func(f frame) bool { return len(f.cards()) > 0 }, func(e terminal.Event) error { return window.Work.AnswerJob(e.Job, e.QuestionID, "left") }},
		{"a study", study, func() <-chan terminal.Event { return window.Tree.Study(t.Context()) },
			func(f frame) bool { return strings.Contains(f.raw, "Which way for "+study) }, func(e terminal.Event) error { return window.Tree.Answer(t.Context(), e.QuestionID, "left") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			events := c.stream()
			var asked terminal.Event
			for asked = range events {
				if asked.Kind == terminal.Question {
					break
				}
			}
			if asked.Kind != terminal.Question || asked.Withdrawn || len(asked.Choices) != 2 {
				t.Fatalf("not asked: %+v", asked)
			}
			if c.open != nil {
				w.p.shows("the question on the page", c.open)
			}
			backs[c.words]()
			gone, last := false, terminal.Event{}
			for last = range events {
				gone = gone || last.Kind == terminal.Question && last.Withdrawn && last.QuestionID == asked.QuestionID
			}
			if !gone || last.Kind != terminal.Finished {
				t.Fatalf("taken back: %v, the end: %+v", gone, last)
			}
			if c.open != nil {
				w.p.shows("no question on the page", func(f frame) bool { return !c.open(f) })
			}
			if err := c.answer(asked); err == nil {
				t.Fatal("a late click was taken")
			}
		})
	}

	// The same on the page alone, while the map is drawn and in the conversation.
	w.p.do("map", "create", map[string]any{})
	w.p.shows("the question under the map", func(f frame) bool { id, _ := drawingAsks(f); return id != "" })
	backs[study]()
	w.p.shows("no question under the map", func(f frame) bool { id, _ := drawingAsks(f); return id == "" })
	w.say("Talk about it")
	f := w.p.shows("the question in the conversation", asks)
	backs["Talk about it"]()
	w.p.shows("the reply without it", func(f frame) bool { return !asks(f) && ended(1)(f) })
	if got := w.p.ask("/api/act", map[string]any{"card": f.Act.Card, "token": f.Act.Tokens["choice:"+f.Decision.Choices[0].ID+"/"+f.Decision.Choices[0].Value],
		"action": "decide", "choice": f.Decision.Choices[0].ID, "value": f.Decision.Choices[0].Value}); got["status"] == "done" {
		t.Fatalf("a late click was taken: %v", got)
	}
}

// A study waits for the answer to its engine's question. It is given on the page, and both
// windows then go on.
func TestStudyAsks(t *testing.T) {
	const study = "Divide this software project"
	w := plant(t, tangled)
	w.asksAt(study, threeParts)
	w.click(w.tree("the offer", func(s web.TreeState) bool { return s.Offer.Study != "" }), "study", nil)
	s := w.tree("the question", func(s web.TreeState) bool { return s.Question != nil })
	if !s.Running || len(s.Question.Choices) != 2 {
		t.Fatalf("%+v", s)
	}
	if why := w.press(s, "answer", map[string]any{"question": s.Question.ID, "choice": "nowhere"}); why == "" {
		t.Fatal("a choice that is not there was taken")
	}
	w.click(s, "answer", map[string]any{"question": s.Question.ID, "choice": "right"})
	if s = w.tree("the proposal", func(s web.TreeState) bool { return s.Study != nil && !s.Running }); s.Question != nil {
		t.Fatalf("it still asks: %+v", s.Question)
	}
}

// Words that fit two branches as well: the user chooses the father with one click, on the
// page, in the terminal, and in the reply of a conversation that orders such work.
func TestTwoFathersFit(t *testing.T) {
	w := plant(t, map[string]string{
		"main.js":            "import './screens/prices.js'\nimport './lists/prices.js'\n",
		"screens/prices.js":  "export const prices = 1\n",
		"lists/prices.js":    "export const prices = 2\n",
		"screens/README.txt": "x\n",
	})
	s := w.study()
	w.click(s, "choose", map[string]any{"choice": s.Study.Proposal.Choice})
	s = w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	w.click(s, "suggest", map[string]any{"words": "prices"})
	s = w.tree("the two fathers", func(s web.TreeState) bool { return s.Suggestion != nil })
	if len(s.Suggestion.Choices) != 2 {
		t.Fatalf("%+v", s.Suggestion)
	}
	glass, err := w.r.needsOfTerminal(nil).Tree.Suggest(t.Context(), "prices", "")
	if err != nil || len(glass.Choices) != 2 || glass.Question != s.Suggestion.Question {
		t.Fatalf("%+v %v", glass, err)
	}
	if at, err := w.r.needsOfTerminal(nil).Tree.Suggest(t.Context(), "prices", glass.Choices[1].ID); err != nil || len(at.Choices) != 0 || !strings.HasPrefix(at.Address, glass.Choices[1].ID+"/") {
		t.Fatalf("%+v %v", at, err)
	}
	father := s.Suggestion.Choices[0].ID
	w.click(s, "father", map[string]any{"choice": father})
	s = w.tree("the branch under it", func(s web.TreeState) bool { return s.Suggestion != nil && len(s.Suggestion.Choices) == 0 })
	if !strings.Contains(s.Suggestion.Question, "/prices under ") {
		t.Fatalf("%+v", s.Suggestion)
	}
	w.click(s, "cancel", nil)
	w.tree("nothing is asked", func(s web.TreeState) bool { return s.Suggestion == nil })

	// In the stream of a worker, for a task that names no place.
	window := w.r.needsOfTerminal(nil)
	var last terminal.Event
	asked := false
	for last = range window.Work.Build(t.Context(), terminal.Task{Title: "prices", Do: "prices"}, terminal.Choice{}) {
		if last.Kind == terminal.Question && !last.Withdrawn {
			if asked = true; !strings.Contains(last.Text, "Where does “prices” belong?") || len(last.Choices) != 3 || !last.Choices[2].No { // the third closes the question
				t.Fatalf("%+v", last)
			}
			if err := window.Work.AnswerJob(last.Job, last.QuestionID, last.Choices[0].ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	all, err := w.r.work.Runs()
	if !asked || err != nil || len(all) != 1 || !strings.Contains(all[0].Report, "Hello") {
		t.Fatalf("asked %v: %+v %v, the end %+v", asked, all, err, last)
	}
}
