//go:build linux

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// cardKey hands event to the Board's cards as the input loop does: the
// typing guard sees every key first.
func cardKey(w *Workspace, event KeyEvent) {
	w.countKey(event)
	if !w.boardTypingKey(event) {
		w.handleV2CardKey(event)
	}
}

// The plan-only guard's undo changes files: u then an Enter typed at once
// cancels it, and only an Enter a moment after u runs it.
func TestGuardUndoNeedsADeliberateEnter(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.guard.alert = &guardAlert{at: time.Now(), paths: []string{"x.py"}, wasDirty: map[string]bool{}}
	w.guard.last = guardSnapshot{top: t.TempDir(), files: guardFiles("x.py", "??", "1")}
	top := w.guard.last.top
	if err := os.WriteFile(filepath.Join(top, "x.py"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.guardSource = func(context.Context) (guardSnapshot, error) {
		return guardSnapshot{top: top, files: guardFiles("x.py", "??", "1")}, nil
	}
	at := time.Now()
	if !w.handleV2CardKey(KeyEvent{Type: KeyRune, Rune: 'u', At: at}) || !w.handleV2CardKey(KeyEvent{Type: KeyEnter, At: at.Add(100 * time.Millisecond)}) {
		t.Fatal("keys not taken")
	}
	time.Sleep(200 * time.Millisecond)
	if a, _, armed, _ := w.guardPaint(); a == nil || armed {
		t.Fatalf("an Enter typed right after u ran or kept the undo: alert %+v armed %v", a, armed)
	}
	if _, err := os.Stat(filepath.Join(top, "x.py")); err != nil {
		t.Fatalf("an Enter typed right after u undid x.py: %v", err)
	}
	if !strings.Contains(dvOutput(w), "That Enter came too soon, so nothing was undone") {
		t.Fatalf("an Enter right after u: answer %q", dvOutput(w))
	}

	at = at.Add(5 * time.Second)
	if !w.handleV2CardKey(KeyEvent{Type: KeyRune, Rune: 'u', At: at}) || !w.handleV2CardKey(KeyEvent{Type: KeyEnter, At: at.Add(time.Second)}) {
		t.Fatal("keys not taken")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if a, _, _, _ := w.guardPaint(); a == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a deliberate Enter did not run the undo")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A choice letter on the Marshal's question answers only as a single key: a
// letter right behind it is typed text, and nothing is sent.
func TestAskLetterInATypedWordAnswersNothing(t *testing.T) {
	w, _, tr := boardWithNativeChat(t)
	p, err := parseMarshalProposal(askProposalLine(exampleAskQuestion, exampleAskChoices))
	if err != nil {
		t.Fatal(err)
	}
	w.openAsk(p)
	c := newTypingClock(t)
	at := c.now.Add(time.Second)
	c.advance(at)
	cardKey(w, KeyEvent{Type: KeyRune, Rune: 'l', At: at})
	at = at.Add(100 * time.Millisecond)
	c.advance(at)
	cardKey(w, KeyEvent{Type: KeyRune, Rune: 'e', At: at})
	c.advance(at.Add(5 * time.Second))
	if w.currentAsk() == nil || len(tr.sentTurns()) != 0 {
		t.Fatalf("l in a typed word answered the question: open %v sent %q", w.currentAsk() != nil, tr.sentTurns())
	}

	at = c.now.Add(time.Second)
	c.advance(at)
	cardKey(w, KeyEvent{Type: KeyRune, Rune: 'l', At: at})
	c.advance(at.Add(time.Second))
	if w.currentAsk() != nil {
		t.Fatal("a single l did not answer the question")
	}
	chatWaitFor(t, "the answer", func() bool { return len(tr.sentTurns()) == 1 })
	if got := tr.sentTurns(); got[0] != "leave it" {
		t.Fatalf("sent %q, want \"leave it\"", got)
	}
}

// x releases the owner's hold only as a single key: a letter right behind
// it is typed text, and the hold stays.
func TestHoldReleaseInATypedWordReleasesNothing(t *testing.T) {
	w, _ := changeChatWorkspace(t, []taskSpec{{"a", marshal.Queued}})
	hp, err := parseMarshalProposal(ownerHoldProposalLine(`["a"]`, "Owner: hold a"))
	if err != nil {
		t.Fatal(err)
	}
	w.applyHold(hp)
	if card := w.currentChange(); card == nil || !card.ownerHold() {
		t.Fatalf("no owner hold card: %+v", card)
	}
	c := newTypingClock(t)
	at := c.now.Add(time.Second)
	c.advance(at)
	cardKey(w, KeyEvent{Type: KeyRune, Rune: 'x', At: at})
	at = at.Add(100 * time.Millisecond)
	c.advance(at)
	cardKey(w, KeyEvent{Type: KeyRune, Rune: 'a', At: at})
	c.advance(at.Add(5 * time.Second))
	if !w.marshalSession().isHeldFor("run", "a") {
		t.Fatal("x in a typed word released the hold")
	}

	at = c.now.Add(time.Second)
	c.advance(at)
	cardKey(w, KeyEvent{Type: KeyRune, Rune: 'x', At: at})
	c.advance(at.Add(time.Second))
	if w.marshalSession().isHeldFor("run", "a") {
		t.Fatal("a single x did not release the hold")
	}
}
