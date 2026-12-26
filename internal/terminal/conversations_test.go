package terminal

import (
	"context"
	"errors"
	"testing"
)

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

// Going back makes a copy: its message stands in the box, and what stood there is
// set aside.
func TestGoBack(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 4)
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		if id == "copy" {
			return []Past{{FromUser: true, Text: "Plant beans", Turn: "n1"}, {Pieces: inOne("Planted.")}}, nil
		}
		return []Past{{FromUser: true, Text: "Plant beans", Turn: "t1"}, {Pieces: inOne("Planted.")},
			{FromUser: true, Text: "Now peas", Turn: "t2"}, {Pieces: inOne("Peas too."), Facts: Facts{Engine: "one"}}}, nil
	}
	needs.CopyConversation = func(_ context.Context, id, before string) (Copied, error) {
		did <- id + "<" + before
		if before == "t2" {
			return Copied{ID: "copy", Text: "Now peas"}, nil
		}
		return Copied{ID: "copy"}, nil
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("Peas too.")
	s.press("half a thought")
	s.sees("half a thought")
	s.tap("[ Actions ]", "  Go back to an earlier message")
	s.sees("  Plant beans")
	s.show("GO BACK")
	s.tap("  Now peas")
	s.did(did, "c1<t2")
	s.sees("[ + ] Now peas")
	s.sees("What was in the box is set aside")
	s.loses("Peas too.")
	s.sees("Planted.")
	s.tap("[ Send ]")
	if m := <-w.sent; m.Conversation != "copy" || m.Text != "Now peas" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	w.stream <- Event{Kind: TextPiece, Conversation: "copy", Turn: "n2", Text: "Again."}
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one"}}
	close(w.stream)
	s.tap("[ Details ]", "[ Go back to before this message ]") // a reply that came here knows its turn too
	s.did(did, "copy<n2")
	s.loses("Again.")
	s.tap("[ Conversations ]", "[ Change ]", "[ Go on in a copy ]")
	s.did(did, "c1<")
}

// A conversation that was opened says what it goes on with before any list has come.
func TestOpenedConversationNamesItsEngine(t *testing.T) {
	_, needs := permitted()
	listed := make(chan struct{})
	t.Cleanup(func() { close(listed) })
	needs.Engines = func(context.Context) ([]Engine, Choice, error) { <-listed; return nil, Choice{}, errors.New("over") }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Which?", Choice: Choice{EngineID: "claude", ModelID: "claude-haiku-5-5"}}, {Pieces: inOne("This one.")}}, nil
	}
	s := sit(t, needs)
	s.sees("Looking for the engines")
	s.menu("Conversations")
	s.tap("Fix the date")
	s.sees("Claude Code Claude Haiku 5.5")
	s.loses("Looking for the engines")
}

// Deleting the conversation on the screen says both: that it is gone, and where the text is.
func TestDeletedWithTextInTheBox(t *testing.T) {
	_, needs := joined()
	needs.DeleteConversation = func(context.Context, string) error { return nil }
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("The one in the title.")
	s.press("half a thought")
	s.sees("half a thought")
	s.post(func(w *window) { w.openAbout(Conversation{ID: "c1", Title: "Name the project's parts"}) })
	s.tap("[ Delete it ]", "[ Yes, delete it ]")
	s.sees("It is deleted. " + isAside)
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

func TestConversationsChange(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 8)
	needs.RenameConversation = func(_ context.Context, id, title string) error { did <- id + "=" + title; return nil }
	needs.DeleteConversation = func(_ context.Context, id string) error { did <- "delete " + id; return nil }
	needs.PinConversation = func(_ context.Context, id string, on bool) error { did <- "pin " + id; return nil }
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.did(w.opened, "c1")
	s.sees("Which date is wrong?")
	s.tap("[ Conversations ]")
	s.show("CONVERSATIONS WITH BUTTONS")
	s.tap("[ Change ]")
	s.press(" again")
	s.tap("[ Save the name ]")
	s.did(did, "c1=Name the project's parts again")
	s.tap("[ Change ]", "[ Keep it at the top ]")
	s.did(did, "pin c1")
	s.tap("[ Change ]", "[ Delete it ]", "[ Yes, delete it ]")
	s.did(did, "delete c1")
	s.loses("Which date is wrong?") // it was on the screen
}
