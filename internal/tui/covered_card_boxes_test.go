//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
)

// deliveryBoard is a Board whose card asks for the delivery of a finished run.
func deliveryBoard(t *testing.T) *Workspace {
	t.Helper()
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	w.endOpening()
	delivery := permission.Request{Kind: permission.OwnerDeliveryKind, Object: "main", OwnerConfirmation: true, RunID: "RUN-deliver", Scope: "1 file changed", Reason: "Reviewed", Detail: "c0ffee"}
	run := marshal.Run{State: marshal.Verifying, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Merged}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	w.permissions.inbox = []permission.Request{delivery}
	w.deliveryStatus = func(string) (permission.Request, bool) { return delivery, false }
	w.setMarshalPanel(newMarshalPanel(delivery.RunID, "codex", run, ""))
	return w
}

// Whatever lies over the Board's card, a key of the card answers nothing there.
func TestNoBoxOverACardLetsItsKeysThrough(t *testing.T) {
	for name, open := range map[string]func(w *Workspace){
		"the keys":   func(w *Workspace) { w.openBoardHelp() },
		"Ctrl+K":     func(w *Workspace) { statusPress(t, w, "\x0b") },
		"an answer":  func(w *Workspace) { w.setOutput("Tasks: 1 of 1 done\nWorkers: none", false) },
		"no box yet": nil,
	} {
		t.Run(name, func(t *testing.T) {
			w := deliveryBoard(t)
			waitingFrame(w, 120, 40)
			d, ok := w.v2HomeDecisionNow(time.Now())
			if !ok || d.kind != decisionDelivery || w.boardUI.decisionRev == "" || len(d.card.Actions) == 0 {
				t.Fatalf("the Board shows no card: %q %q", d.kind, w.boardUI.decisionRev)
			}
			if open == nil {
				if w.boxOverBoard() {
					t.Fatal("the Board says that a box covers the card")
				}
				return
			}
			open(w)
			if !w.boxOverBoard() {
				t.Fatal("the Board does not know of the box")
			}
			keys := []string{"y", "n"}
			for _, k := range d.card.Actions {
				if len(k.Key) == 1 {
					keys = append(keys, k.Key)
				}
			}
			for _, key := range keys {
				open(w)
				statusPress(t, w, key)
				if w.typing.ask != nil || len(w.permissions.inbox) != 1 || w.GetUIState().LastCommand != "" {
					t.Fatalf("%s answered the covered card: asked %+v, ran %q", key, w.typing.ask, w.GetUIState().LastCommand)
				}
				if name == "an answer" && w.GetUIState().LastOutput != coveredCardNote {
					t.Errorf("%s over the answer says %q", key, w.GetUIState().LastOutput)
				}
				w.palette.Close()
				w.boardHelp.Store(false)
			}
		})
	}
}

// The keys that the card names itself count as its answers, others do not.
func TestCardsOwnKeysCountAsItsAnswers(t *testing.T) {
	w := deliveryBoard(t)
	waitingFrame(w, 120, 40)
	d, _ := w.v2HomeDecisionNow(time.Now())
	own := "yn"
	for _, k := range d.card.Actions {
		if r := []rune(k.Key); len(r) == 1 {
			own += k.Key
			if !w.answersCoveredCard(KeyEvent{Type: KeyRune, Rune: r[0]}) {
				t.Errorf("%q (%s) is not known as an answer", k.Key, k.Label)
			}
		}
	}
	for _, r := range "zZ9?/" {
		if !strings.ContainsRune(own, r) && w.answersCoveredCard(KeyEvent{Type: KeyRune, Rune: r}) {
			t.Errorf("%q counts as an answer", r)
		}
	}
	if w.answersCoveredCard(KeyEvent{Type: KeyEnter}) {
		t.Error("Enter counts as an answer")
	}
	w.boardUI.decisionRev = ""
	if w.answersCoveredCard(KeyEvent{Type: KeyRune, Rune: 'y'}) {
		t.Error("y counts as an answer without a card on the screen")
	}
}

// The delivery card at 80 columns still says what is delivered, where to, and
// its keys.
func TestDeliveryCardAtEightyColumns(t *testing.T) {
	w := deliveryBoard(t)
	frame := waitingFrame(w, 80, 24)
	for _, want := range []string{"main", "1 file changed"} {
		if !strings.Contains(frame, want) {
			t.Errorf("no %q in:\n%s", want, frame)
		}
	}
	d, _ := w.v2HomeDecisionNow(time.Now())
	for _, k := range d.card.Actions {
		if !strings.Contains(frame, k.Label) {
			t.Errorf("no key %q %q in:\n%s", k.Key, k.Label, frame)
		}
	}
}
