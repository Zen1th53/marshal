package tui

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The numbers of a question with several answers mark and unmark. Enter sends
// all that is marked, with the owner's own words after it.
func TestOwnConversationQuestionWithSeveralAnswers(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "several-answers")
	client := &mutationClient{submitted: make(chan control.Command, 1)}
	w.executionClient = client
	question := func(id control.Ref) control.PermissionQuestion {
		return control.PermissionQuestion{ID: id, Text: "Which parts?", Multiple: true, FreeText: true,
			Options: []control.PermissionOption{{Label: "one"}, {Label: "two"}, {Label: "three"}}}
	}
	s := &handSession{w: w, id: "own", name: "Claude", asks: []control.PermissionRequest{
		{ID: "ask", NeedsAnswers: true, Questions: []control.PermissionQuestion{question("a"), question("b")}}}}
	s.firstAskLocked()
	press := func(event KeyEvent) string {
		t.Helper()
		s.handFrame(100, 30)
		event.At = s.drawnAt.Add(time.Hour)
		if !s.cardKey(event) {
			t.Fatalf("the card did not take %+v", event)
		}
		lines, _, _ := s.handFrame(100, 30)
		return StripANSI(strings.Join(lines, "\n"))
	}
	enter := KeyEvent{Type: KeyEnter}

	s.handFrame(100, 30)
	if empty := enter; s.cardKey(empty) || len(s.answers) != 0 {
		t.Fatal("Enter answered with nothing marked")
	}
	press(runeKey('3'))
	press(runeKey('2'))
	if shown := press(runeKey('1')); !strings.Contains(shown, "*1 one") || !strings.Contains(shown, "*2 two") || !strings.Contains(shown, "*3 three") {
		t.Fatalf("the marks are not shown:\n%s", shown)
	}
	if shown := press(runeKey('2')); strings.Contains(shown, "*2 two") || !strings.Contains(shown, "press the numbers, then Enter") {
		t.Fatalf("a second press did not unmark:\n%s", shown)
	}
	if shown := press(enter); !strings.Contains(shown, "question 2 of 2") || strings.Contains(shown, "*") {
		t.Fatalf("the second question:\n%s", shown)
	}
	press(runeKey('2'))
	s.view.Insert("and the tests")
	press(enter)

	var got control.ChatDecide
	select {
	case command := <-client.submitted:
		got, _ = command.Operation.(control.ChatDecide)
	case <-time.After(5 * time.Second):
		t.Fatal("no answer was sent")
	}
	var answers []chattransport.Answer
	if err := json.Unmarshal([]byte(got.Message), &answers); err != nil {
		t.Fatal(err)
	}
	want := []chattransport.Answer{{Question: "a", Values: []string{"three", "one"}}, {Question: "b", Values: []string{"two", "and the tests"}}}
	if !got.Allow || got.AskID != "ask" || got.Session != "own" || !reflect.DeepEqual(answers, want) {
		t.Fatalf("sent %+v", got)
	}
	if len(s.asks) != 0 || s.view.Text() != "" {
		t.Fatalf("the card stays: %+v, %q", s.asks, s.view.Text())
	}
}

// A window with no row for the card shows nothing to answer, so no key does.
func TestOwnConversationCardWithoutARowTakesNoAnswer(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	for _, size := range [][2]int{{100, 3}, {100, 4}, {9, 30}} {
		question := control.PermissionQuestion{ID: "q", Text: "Which?", Options: []control.PermissionOption{{Label: "one"}}}
		s := &handSession{w: w, id: "own", name: "Claude", asks: []control.PermissionRequest{{ID: "tool", Tool: "Bash"}, {ID: "question", NeedsAnswers: true, Questions: []control.PermissionQuestion{question}}}}
		for len(s.asks) > 0 {
			s.firstAskLocked()
			asked := len(s.asks)
			// The card was on the screen before the window became small.
			for _, before := range []bool{false, true} {
				if before {
					s.handFrame(100, 30)
				}
				s.handFrame(size[0], size[1])
				for _, r := range "yn1" {
					event := runeKey(r)
					event.At = time.Now().Add(time.Hour)
					s.cardKey(event)
				}
				if len(s.asks) != asked || len(s.answers) != 0 {
					t.Fatalf("%v, drawn before %v: an unseen card was answered: %+v", size, before, s.asks)
				}
			}
			// With room again it is answered as always.
			s.handFrame(100, 30)
			event := runeKey(map[bool]rune{true: '1', false: 'n'}[s.asks[0].NeedsAnswers])
			event.At = s.drawnAt.Add(time.Hour)
			if s.asks[0].NeedsAnswers {
				break
			}
			if s.cardKey(event); len(s.asks) != asked-1 {
				t.Fatalf("%v: the card is not answered with room again", size)
			}
		}
	}
}
