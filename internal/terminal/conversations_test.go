package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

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

// What was written and not sent stays behind with a click, and is not lost. What is written
// after the click is for the other conversation. When that fails, nothing has happened.
func TestUnsentTextStaysBehind(t *testing.T) {
	w, needs := joined()
	begin, read := make(chan error), needs.OpenConversation
	needs.OpenConversation = func(ctx context.Context, id string) ([]Past, error) {
		if err := <-begin; err != nil {
			return nil, err
		}
		return read(ctx, id)
	}
	s := sit(t, needs)
	box := func(want string) {
		t.Helper()
		s.until("have "+want+" in the box", func() bool {
			return s.within(func(w *window) bool { return !w.busy && w.draft.String() == want })
		})
	}
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c9"})
	s.press("old words")
	s.sees("old words")

	s.menu("Conversations")
	s.tap("Fix the date in the report")
	s.press(" go on")
	s.sees("go on")
	begin <- errors.New("no")
	box("old words go on")
	s.sees("could not be opened")

	s.menu("Conversations")
	s.tap("Fix the date in the report")
	s.sees("set aside, behind [ + ]")
	s.press("new")
	begin <- nil
	<-w.opened
	s.sees("Which date is wrong?")
	box("new")
	s.tap("[ + ]", "Take back: old words go on")
	box("old words go on")

	s.tap("[ New conversation ]")
	s.sees("A new conversation")
	box("")
	s.press("mine")
	s.sees("mine")
	s.menu("New conversation") // it is one already
	box("mine")
	s.menu("Conversations")
	s.tap("Fix the date in the report")
	begin <- nil
	<-w.opened
	s.sees("Which date is wrong?")
	box("")
	s.press("here")
	s.sees("here")
	s.post(func(w *window) { w.openAgain("c2") }) // read again, not left
	begin <- nil
	<-w.opened
	box("here")
}

// The last line says everything else in fewer words before it cuts the name of a model.
func TestModelIsNotCut(t *testing.T) {
	_, needs, _, _ := two()
	line := func(cols int, how func(*window)) string {
		rows := strings.Split(frame(needs, cols, 30, func(w *window) {
			w.engines, w.choice, _ = needs.Engines(context.Background())
			w.project.Name, w.web, w.full = "garden-with-a-long-name", "x", "context 12%"
			for i := range w.engines {
				w.engines[i].Models[0].Name = "Remarkable " + w.engines[i].Models[0].Name
			}
			asked := w.now().Add(-80 * time.Minute)
			w.main.turn = &turn{began: true, cancel: func() {}, since: asked}
			w.question(w.main, w.main.turn, Event{Kind: Question, QuestionID: "q", Text: "Dig?", At: asked, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
			w.draft.Set("some words")
			how(w)
		}), "\n")
		return rows[len(rows)-1]
	}
	one := func(*window) {}
	pair := func(w *window) { w.second = swift }
	worker := func(w *window) {
		k := &talk{job: &job{title: "Build", with: swift}, turn: w.main.turn, entries: w.main.entries}
		w.jobs, w.at = []*talk{k}, k
	}
	for cols := 30; cols <= 160; cols++ {
		if l := line(cols, one); !strings.Contains(l, "Remarkable Large") {
			t.Errorf("one, %d: %q", cols, l)
		}
		if l := line(cols, worker); !strings.Contains(l, "Remarkable Swift") {
			t.Errorf("worker, %d: %q", cols, l)
		}
		if l := line(cols, pair); cols >= 44 && (!strings.Contains(l, "Remarkable Large") || !strings.Contains(l, "+ ") || !strings.Contains(l, "Remarkable Swift")) {
			t.Errorf("two, %d: %q", cols, l)
		}
	}
	for _, cols := range []int{30, 44, 60, 80, 100, 130} {
		t.Logf("%d\n%s\n%s\n%s", cols, line(cols, one), line(cols, pair), line(cols, worker))
	}
}
