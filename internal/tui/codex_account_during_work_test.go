package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The question about the Codex account does not wait until the work has ended:
// a used-up account is what holds the work up. Only a command that runs on the
// Board makes the answer wait.
func TestCodexAccountCardIsAnsweredDuringWork(t *testing.T) {
	run := func(mode marshal.WorkMode) marshal.Run {
		r := marshal.Run{State: marshal.Dispatching, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(),
			Tasks: []marshal.Task{{PlanTaskID: "order-1", Title: "store", Worker: "codex", State: marshal.Dispatched}}}
		r.Settings.WorkMode = mode
		return r
	}
	for name, work := range map[string]func(t *testing.T, w *Workspace){
		"a Manual build": func(t *testing.T, w *Workspace) {
			t.Cleanup(w.trackManualBuild(nil, nil, "R-1", "codex", "build", "order-1"))
			w.setMarshalPanel(newMarshalPanel("R-1", "codex", run(marshal.WorkModeManual), "building order-1"))
			if !w.manualBuildRunning("R-1") {
				t.Fatal("no build runs")
			}
		},
		"an Auto run": func(t *testing.T, w *Workspace) {
			m := w.marshalSession()
			m.mu.Lock()
			m.runID, m.provider, m.busy = "R-1", "codex", true
			m.mu.Unlock()
			p := newMarshalPanel("R-1", "codex", run(marshal.WorkModeAuto), "")
			p.Board.Run.Driving = true
			w.setMarshalPanel(p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			defer w.Close()
			s, switched := codexAccounts(t, w, true, "~/.codex", "~/.codex-2")
			work(t, w)
			d, ok := w.codexAccountDecision(time.Now())
			if !ok {
				t.Fatal("the card is not asked")
			}
			w.commandBusy.Store(true)
			if _, err := w.decideFromYou(t.Context(), d, true, ""); err == nil || len(switched()) != 0 {
				t.Fatalf("answered while a command runs: %v", err)
			}
			w.commandBusy.Store(false)

			a := consoleAttention{w: w}
			attentionPaint(&a, true)
			attentionPress(&a, runeKey('y'))
			attentionPress(&a, KeyEvent{Type: KeyEnter})
			if got := switched(); s.CodexCard() != nil || len(got) != 1 {
				t.Fatalf("card %+v, used %v", s.CodexCard(), got)
			}
		})
	}
}
