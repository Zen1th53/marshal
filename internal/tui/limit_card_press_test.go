//go:build linux

package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

func lowLimitCard(t *testing.T, w *Workspace) (console.AttentionItem, bool) {
	t.Helper()
	for _, it := range w.attentionQueue().items {
		if it.Card.Kind == decisionLimitLow {
			return it, true
		}
	}
	return console.AttentionItem{}, false
}

// An attached window answers the low-limit card in the host. The host takes the
// answer only for the card that window showed: not for another reset, not for an
// answer the card never had, and not a second time.
func TestLowLimitAnswerFromAnAttachedWindow(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	low := limitLow{provider: "claude", window: "weekly", left: 9, resets: time.Now().Add(2 * time.Hour), next: "codex", nextKnown: true}
	w.setLimitLow(&low)
	key := limitLowDecision(low, time.Now()).key
	other := low
	other.resets = low.resets.Add(24 * time.Hour)
	press := func(key, choice string) (string, error) {
		return w.pressForClient(t.Context(), hostCardPress{Kind: pressStateCard, Key: key, Choice: choice})
	}
	for name, p := range map[string][2]string{
		"another reset":        {limitLowDecision(other, time.Now()).key, limitLowWait + "="},
		"an engine not on it":  {key, limitLowContinue + "=agy"},
		"an answer it has not": {key, finishedSeen + "="},
	} {
		if _, err := press(p[0], p[1]); !errors.Is(err, errCardGone) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, open := lowLimitCard(t, w); !open {
		t.Fatal("a refused answer closed the card")
	}
	if text, err := press(key, limitLowWait+"="); err != nil || !strings.Contains(text, "stays your Marshal") {
		t.Fatalf("%q %v", text, err)
	}
	if _, open := lowLimitCard(t, w); open {
		t.Fatal("the card stays after its answer")
	}
	if _, err := press(key, limitLowWait+"="); !errors.Is(err, errCardGone) {
		t.Fatalf("answered twice: %v", err)
	}
}

// The offer goes when the engine has room again, and the same limit read a
// little differently keeps the keys of the card that is on screen.
func TestLowLimitOfferWithdrawnAndKept(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	low := limitLow{provider: "claude", window: "weekly", left: 9, resets: time.Now().Add(2 * time.Hour), next: "codex", nextKnown: true}
	first := low
	w.setLimitLow(&first)
	before, open := lowLimitCard(t, w)
	if !open {
		t.Fatal("no card")
	}
	again := low
	again.left, again.resets = 7, low.resets.Add(time.Second)
	w.setLimitLow(&again)
	if after, open := lowLimitCard(t, w); !open || after.Card.Revision != before.Card.Revision || after.Card.Title == before.Card.Title {
		t.Fatalf("a new reading of the same limit: %+v, was %+v", after.Card, before.Card)
	}
	w.setLimitLow(nil)
	if _, open := lowLimitCard(t, w); open {
		t.Fatal("the card stays although there is room again")
	}
	if _, err := w.decideStateCard(limitLowDecision(low, time.Now()).key, limitLowContinue, "codex"); !errors.Is(err, errStateCardGone) {
		t.Fatalf("an answer to an offer that is gone: %v", err)
	}
}
