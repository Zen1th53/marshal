//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// y on a delivery that stopped asks first; Enter then tries the delivery again.
// When the stop is over by then, nothing is run.
func TestYesOnAStoppedDeliveryAsksThenRetries(t *testing.T) {
	for name, over := range map[string]bool{"still stopped": false, "over meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			ran := recordStopCommands(t)
			w := emptyBoardWorkspace(t)
			t.Cleanup(w.Close)
			t.Cleanup(func() { v2Cards.Delete(w) })
			w.homeBoard = true
			w.endOpening()
			run := marshal.Run{State: marshal.Verifying, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Merged}}}
			run.Settings.WorkMode = marshal.WorkModeAuto
			stop := &control.MarshalDeliveryStop{Reason: "notes.txt is in the way.", Next: app.RetryUntrackedDelivery, RetryClose: true}
			w.setMarshalPanel(hostMarshalPanel(control.MarshalExecutionState{RunID: "RUN-stopped", Run: run, Error: stop.Reason, DeliveryStop: stop}, "codex"))
			w.frameLinesFull(120, 40)
			if p := homePrimaryOf(w.boardV2(), w.homeIn()); p.kind != "delivery" {
				t.Fatalf("the fixture offers %q (%s)", p.kind, p.label)
			}
			w.homeYesKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()})
			ask := w.typing.ask
			if ask == nil || ask.label != retryDeliveryLabel || len(*ran) != 0 {
				t.Fatalf("y alone ran %q, asked %+v", *ran, ask)
			}
			want := []string{"/marshal close"}
			if over {
				run.State = marshal.Closed
				w.setMarshalPanel(newMarshalPanel("RUN-stopped", "codex", run, ""))
				want = nil
			}
			ask.act()
			w.commandWG.Wait()
			if !slices.Equal(*ran, want) {
				t.Errorf("Enter ran %q, want %q", *ran, want)
			}
		})
	}
}

// y on the close of a Manual run only asks; Enter closes.
func TestYesOnTheCloseOfAManualRunAsks(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.screen = NewScreen(nil)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	w.homeBoard = true
	w.endOpening()
	run := marshal.Run{State: marshal.Verifying, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual, ReworkLimit: 2},
		ManualVerificationCommit: "c0ffee", Tasks: []marshal.Task{{PlanTaskID: "order-1", Title: "Add mul", Worker: "codex", State: marshal.Merged}}}
	w.setMarshalPanel(newMarshalPanel("R-1", "codex", run, ""))
	w.frameLinesFull(120, 40)
	p := homePrimaryOf(w.boardV2(), w.homeIn())
	if p.manual == nil || p.manual.step != "close" {
		t.Fatalf("the fixture offers %q (%s)", p.kind, p.label)
	}
	before := w.GetUIState().LastCommand
	w.homeYesKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()})
	ask := w.typing.ask
	if ask == nil || ask.label != p.label || w.GetUIState().LastCommand != before {
		t.Fatalf("y alone did %q, asked %+v", w.GetUIState().LastCommand, ask)
	}
	ask.act()
	w.commandWG.Wait()
	if got := w.GetUIState().LastCommand; !strings.HasPrefix(got, "/marshal close") {
		t.Errorf("Enter ran %q", got)
	}
}
