package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

func TestAttachedWindowSaysThatThePlanWasRefused(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	window, client := pair.open(true)
	state := func() string {
		window.readHostView(t.Context(), client)
		s, _ := flowState(window.flowInputs())
		return s
	}
	host.markDraftRejected("", "draft validation failed", "tasks[1].mode: must be native or governed", time.Now())
	waitForCrashReport(t, "the refusal", func() bool { return state() == "FIXING PLAN" })

	host.markDraftRejected("", "draft validation failed", "", time.Now().Add(-draftFixBound-time.Minute))
	waitForCrashReport(t, "the owner's turn", func() bool { return state() == "YOUR TURN" })
	if from, ok := fromYou(window.flowInputs()); ok || !strings.Contains(from, "plan refused") {
		t.Fatalf("the owner is not asked: %q %v", from, ok)
	}
	host.clearDraftRejected()
	host.setChatFailure("The Marshal chat stopped: no sign-in.")
	waitForCrashReport(t, "the chat failure", func() bool { return state() == "YOUR TURN" && window.plannerPaneError() != "" })
	host.clearChatFailure()
	waitForCrashReport(t, "the end of it", func() bool { return state() != "YOUR TURN" && window.plannerPaneError() == "" })
}

// slowOwnerClient holds back the answers of the host.
type slowOwnerClient struct {
	*ownerClient
	release chan struct{}
}

func (c *slowOwnerClient) SessionOperation(ctx context.Context, op control.SessionCommand) (control.SessionReply, error) {
	if _, ok := op.Operation.(control.OwnerCommand); ok {
		<-c.release
	}
	return c.ownerClient.SessionOperation(ctx, op)
}

// hostedCardDock is the Console's card dock of an attached window that shows card.
func hostedCardDock(t *testing.T, card hostedCard) (*consoleAttention, *slowOwnerClient, func(string)) {
	t.Helper()
	window, client := attachedWindows(t).open(true)
	slow := &slowOwnerClient{ownerClient: client, release: make(chan struct{})}
	window.executionClient = slow
	window.attached.view = hostView{Host: "h", Cards: []hostedCard{card}}
	a := &consoleAttention{w: window}
	draw := func() { a.sync(true, KeyEvent{}); a.dock.Render(console.ThreadView{Cols: 100, Rows: 30}) }
	draw()
	return a, slow, func(keys string) {
		for _, r := range keys {
			event := KeyEvent{Type: KeyRune, Rune: r}
			if r == '\n' {
				event = KeyEvent{Type: KeyEnter}
			}
			a.handle(event, true, false)
			draw()
		}
		draw()
	}
}

func TestLateRefusalGivesTheCardItsKeysBack(t *testing.T) {
	// The host has no such card, so it refuses the answer.
	a, client, press := hostedCardDock(t, hostedCard{Kind: decisionCrash, Key: "crash:1", Card: vm.Decision{Kind: decisionCrash, Title: "Send it?", Actions: fromYouActions("Yes", "No")}})
	if !a.dock.Offers("y") {
		t.Fatal("the card shows no answer")
	}
	press("y\n")
	if a.dock.Offers("y") {
		t.Fatal("the card can be answered twice while the host is at it")
	}
	close(client.release)
	waitForCrashReport(t, "the keys", func() bool {
		press("")
		a.render(console.ThreadView{Cols: 100, Rows: 30}, true)
		return a.dock.Offers("y")
	})
}

func TestUndoInAnAttachedConsoleIsAskedOnTheCard(t *testing.T) {
	card := hostedCard{Kind: decisionGuard, Key: "guard:1"}
	d := guardDecision(&guardAlert{at: time.Now(), paths: []string{"x.py"}}, "", false, guardUndo{})
	card.Card = d.card
	a, _, press := hostedCardDock(t, card)
	s := &a.w.attached
	a.w.guard.alert = &guardAlert{at: time.Now(), paths: []string{"x.py"}}
	if a.w.guardLook(t.Context()); a.w.guardAlertNow() != nil {
		t.Fatal("the window asks beside its host")
	}
	press("u\n")
	if !a.dock.Offers("y") || !a.dock.Offers("n") || a.dock.Offers("u") {
		t.Fatal("the card does not ask about the undo")
	}
	press("n\n")
	if s.undoAsked("guard:1") || !a.dock.Offers("u") {
		t.Fatal("the undo was not cancelled")
	}
	press("u\n")
	s.mu.Lock()
	s.undoAt = time.Now().Add(-hostUndoAsks)
	s.mu.Unlock()
	press("")
	if !a.dock.Offers("u") {
		t.Fatal("the question about the undo does not expire")
	}
}

func TestAnEndedProviderHasWords(t *testing.T) {
	c := &clientChat{}
	for kind, want := range map[string]string{"exit": "The provider process ended", "error": "The provider reported an error"} {
		if got := c.events(control.JournalRecord{Kind: kind}); len(got) != 1 || got[0].Text != want {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}
