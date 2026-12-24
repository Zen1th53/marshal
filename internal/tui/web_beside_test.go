//go:build linux

package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// A waiting card without a row in the Inbox opens with one press too, and
// opening it answers nothing.
func TestWebOpensACardThatWaitsBeside(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	s := w.v2CardState()
	s.mu.Lock()
	s.state.finished = &finishedCard{runID: "done", title: "The note is done", summary: "1 task delivered to main."}
	s.mu.Unlock()
	w.permissions.inbox = []permission.Request{{Kind: "marshal-tool", Object: "Write note", Who: "Marshal"}}

	f := webboard.FromBoard(w.webBoardFrame())
	if len(f.Inbox.Beside) != 1 || len(f.Inbox.BesideOpen) != 1 || f.Inbox.BesideOpen[0] == "" {
		t.Fatalf("no way to open %+v", f.Inbox)
	}
	token := webboard.ChoiceToken("card/open", f.Inbox.BesideOpen[0])
	if !slices.Contains(webboard.ActionKeys(f), token) {
		t.Fatalf("%q is not among %q", token, webboard.ActionKeys(f))
	}
	open := func(id string) webboard.Result {
		return w.webBoardAct(t.Context(), webboard.Action{Kind: "decide", Card: webboard.CardID(webboard.FromBoard(w.webBoardFrame())), Choice: "card/open", Value: id})
	}
	if res := open("gone"); res.Status != "stale" {
		t.Fatalf("a card that does not exist: %+v", res)
	}
	if res := open(f.Inbox.BesideOpen[0]); res.Status != "done" {
		t.Fatalf("%+v", res)
	}
	f = webboard.FromBoard(w.webBoardFrame())
	if f.Decision == nil || f.Decision.Title != "The note is done" || !f.Inbox.Inspecting {
		t.Fatalf("shown %+v, %+v", f.Decision, f.Inbox)
	}
	if len(w.boardInbox()) != 1 {
		t.Fatal("opening a card answered the other one")
	}
}
