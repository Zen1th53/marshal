package tui

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// clickClient keeps the operations that a window asks the host for.
type clickClient struct {
	mutationClient
	did chan control.SessionOperation
}

func (c *clickClient) SessionOperation(_ context.Context, command control.SessionCommand) (control.SessionReply, error) {
	c.did <- command.Operation
	return control.SessionReply{}, nil
}

func clickSession(t *testing.T, asks ...control.PermissionRequest) (*handSession, *clickClient) {
	t.Helper()
	w, _ := receiptTestWorkspace(t, "clicks")
	client := &clickClient{mutationClient: mutationClient{submitted: make(chan control.Command, 1)}, did: make(chan control.SessionOperation, 4)}
	w.executionClient = client
	choice := func(current string, ids ...string) control.Choices {
		c := control.Choices{Current: control.Ref(current)}
		for _, id := range ids {
			c.Options = append(c.Options, control.Choice{ID: control.Ref(id), Name: "Name of " + id})
		}
		return c
	}
	s := &handSession{w: w, id: "own", name: "Codex", told: map[control.Ref]bool{}, asks: asks, facts: &control.SessionFacts{
		Model: choice("synthetic-large", "synthetic-large", "synthetic-small"), Level: choice("medium", "low", "medium", "high"), Mode: choice("read-only", "read-only", "workspace-write", "full")}}
	s.facts.Mode.Options[2].Forbidden = "not allowed here"
	s.firstAskLocked()
	w.hand.open, w.hand.shown = s, true
	return s, client
}

// screen is the drawn conversation without colours.
func (s *handSession) screen(cols int) []string {
	lines, _, _ := s.handFrame(cols, 30)
	for i := range lines {
		lines[i] = StripANSI(lines[i])
	}
	return lines
}

// clickOn presses the left button on a text of the screen, after wait.
func clickOn(t *testing.T, s *handSession, cols int, text string, wait time.Duration) {
	t.Helper()
	lines := s.screen(cols)
	for row, line := range lines {
		if at := strings.Index(line, text); at >= 0 {
			s.w.handleHandKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row + 1, MouseColumn: VisibleLen(line[:at]) + 1, At: s.drawnAt.Add(wait)})
			return
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", text, strings.Join(lines, "\n"))
}

func (c *clickClient) next(t *testing.T) control.SessionOperation {
	t.Helper()
	select {
	case op := <-c.did:
		return op
	case <-time.After(5 * time.Second):
		t.Fatal("the host was asked for nothing")
		return nil
	}
}

// One click answers the card, also with a message half written. A click elsewhere
// or right after the card appeared answers nothing.
func TestClickAnswersThePermissionCard(t *testing.T) {
	for _, c := range []struct {
		text  string
		cols  int
		allow bool
	}{{"y allow once", 100, true}, {"n refuse", 100, false}, {"n refuse", 34, false}} {
		s, client := clickSession(t, control.PermissionRequest{ID: "ask", Tool: "shell", Summary: "touch synthetic_a"})
		s.view.Insert("half a message")
		clickOn(t, s, c.cols, "touch synthetic_a", time.Hour)
		clickOn(t, s, c.cols, c.text, time.Millisecond)
		if len(s.asks) != 1 {
			t.Fatal("the card was answered by a click that was not for it")
		}
		clickOn(t, s, c.cols, c.text, time.Hour)
		if got := client.next(t); got != (control.AnswerPermission{ID: "ask", Allow: c.allow}) {
			t.Errorf("%s: %+v", c.text, got)
		}
		if len(s.asks) != 0 || s.view.Text() != "half a message" {
			t.Errorf("%s: %d cards, draft %q", c.text, len(s.asks), s.view.Text())
		}
	}
}

func TestClickAnswersQuestions(t *testing.T) {
	options := []control.PermissionOption{{Label: "one"}, {Label: "two"}, {Label: "three"}}
	s, client := clickSession(t, control.PermissionRequest{ID: "ask", NeedsAnswers: true, Questions: []control.PermissionQuestion{
		{ID: "a", Text: "Which?", Options: options}, {ID: "b", Text: "Which parts?", Multiple: true, Options: options}}})
	clickOn(t, s, 100, "2 two", time.Hour)
	clickOn(t, s, 100, "3 three", time.Hour)
	clickOn(t, s, 100, "1 one", time.Hour)
	clickOn(t, s, 100, "3 three", time.Hour)
	clickOn(t, s, 100, "2 two", time.Hour)
	clickOn(t, s, 100, "Send the marked answers", time.Hour)
	select {
	case command := <-client.submitted:
		got := command.Operation.(control.ChatDecide)
		var answers []chattransport.Answer
		if err := json.Unmarshal([]byte(got.Message), &answers); err != nil {
			t.Fatal(err)
		}
		if want := []chattransport.Answer{{Question: "a", Values: []string{"two"}}, {Question: "b", Values: []string{"one", "two"}}}; !got.Allow || !reflect.DeepEqual(answers, want) {
			t.Fatalf("sent %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer was sent")
	}
}

// Two clicks change the model, the thinking level and the mode.
func TestClickChangesTheSettings(t *testing.T) {
	for _, c := range []struct {
		head, row string
		want      control.SessionOperation
	}{
		{"synthetic-large", "synthetic-small", control.ChooseModel{Model: "synthetic-small"}},
		{"medium", "high", control.ChooseLevel{Level: "high"}},
		{"read-only", "workspace-write", control.ChooseMode{Mode: "workspace-write"}},
	} {
		s, client := clickSession(t)
		s.view.Insert("half a message")
		clickOn(t, s, 120, c.head, time.Hour)
		clickOn(t, s, 120, c.row, time.Hour)
		if got := client.next(t); got != c.want {
			t.Errorf("%s: %+v", c.head, got)
		}
		if shown := strings.Join(s.screen(120), "\n"); strings.Contains(shown, "Esc closes") || s.view.Text() != "half a message" {
			t.Errorf("%s: the list stays or the draft is gone:\n%s", c.head, shown)
		}
	}
}

// A bare command opens the same list, each choice on its own row. What Marshal's
// rules forbid is shown and cannot be chosen, and Enter keeps what is in use.
func TestBareCommandOpensTheList(t *testing.T) {
	s, client := clickSession(t)
	s.order(t.Context(), "/mode")
	shown := s.screen(120)
	rows := 0
	for _, line := range shown {
		for _, id := range []string{"* read-only", "  workspace-write", "  full"} {
			if strings.HasPrefix(strings.TrimLeft(line, " ›>"), strings.TrimLeft(id, " ")) {
				rows++
			}
		}
	}
	if rows != 3 {
		t.Fatalf("the list has %d of its 3 rows:\n%s", rows, strings.Join(shown, "\n"))
	}
	clickOn(t, s, 120, "not allowed here", time.Hour)
	s.order(t.Context(), "/mode")
	key := func(k KeyType) { s.w.handleHandKey(t.Context(), KeyEvent{Type: k}) }
	key(KeyEnter)
	s.order(t.Context(), "/mode")
	key(KeyEsc)
	if s.w.handShown() != s {
		t.Fatal("Esc left the conversation and not only the list")
	}
	s.order(t.Context(), "/mode")
	key(KeyDown)
	key(KeyDown)
	key(KeyEnter)
	if got := client.next(t); got != (control.ChooseMode{Mode: "workspace-write"}) || len(client.did) != 0 {
		t.Fatalf("the host was asked for %+v and %d more", got, len(client.did))
	}
}

// The words of the last line do what they name, while no text is in the box.
func TestClickTheLastLineOfAnOwnConversation(t *testing.T) {
	s, client := clickSession(t)
	s.view.SetFocused(true)
	if got := strings.Join(s.screen(120), "\n"); strings.Contains(got, "/ commands") {
		t.Fatalf("the hint names commands:\n%s", got)
	}
	clickOn(t, s, 120, "@ files", 0)
	if s.view.Text() != "@" {
		t.Fatalf("draft %q", s.view.Text())
	}
	s.view.Clear()
	clickOn(t, s, 120, "Ctrl+Y copy", 0)
	if got := strings.Join(s.screen(120), "\n"); !strings.Contains(got, "Nothing to copy yet.") {
		t.Fatalf("no answer to the copy:\n%s", got)
	}
	s.turn = "turn"
	clickOn(t, s, 120, "Esc stops the answer", 0)
	client.next(t)
	clickOn(t, s, 120, "F11 Marshal", 0)
	if s.w.handShown() != nil {
		t.Fatal("the conversation is still shown")
	}
}
