//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// autoRun is an Auto run on the Console's screen, in KEYS.
func autoRun(t *testing.T, w *Workspace, state marshal.RunState, pause *marshal.Pause) {
	t.Helper()
	task := marshal.Queued
	if state == marshal.Dispatching {
		task = marshal.Dispatched
	}
	run := marshal.Run{State: state, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(), Pause: pause,
		Tasks: []marshal.Task{{PlanTaskID: "a", Title: "Add a function", Worker: "codex", State: task}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	// Saved, so that no refresh asks for the mode again.
	if _, err := w.runtime.Store().SetMarshalSettings(t.Context(), w.runtime.ProjectID(), run.Settings, 0); err != nil {
		t.Fatal(err)
	}
	w.refreshBoardSettings(t.Context())
	p := newMarshalPanel("RUN-auto", "codex", run, "")
	p.Board.Run.Driving = state == marshal.Dispatching // a worker is at it
	w.setMarshalPanel(p)
}

func inKeys(w *Workspace) bool {
	c := w.mountedConsole()
	return c != nil && c.focus.keys && !w.composing()
}

// While work runs, s asks to stop it beside a card that waits too. The Enter
// after it answers that question, never the card.
func TestStopKeyBesideAWaitingCard(t *testing.T) {
	w, _ := waitingConsole(t, true)
	autoRun(t, w, marshal.Dispatching, nil)
	dvInbox(w, "one.example")
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "y enter Allow") {
		t.Fatalf("no card waits:\n%s", text)
	}
	waitingPress(w, "s")
	if w.paletteStop.command != "/stop" || !inKeys(w) {
		t.Fatalf("s asked for %q, keys %v:\n%s", w.paletteStop.command, inKeys(w), waitingFrame(w, 120, 40))
	}
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "Stop running work?") {
		t.Fatalf("the question is not on screen:\n%s", text)
	}
	waitingPress(w, "\n")
	pumpUntil(t, w, "the stop", func() bool { return w.GetUIState().LastCommand == "/stop" })
	if w.paletteStop.command != "" || w.GetUIState().LastCommand != "/stop" {
		t.Fatalf("Enter did not stop: last command %q, says %q", w.GetUIState().LastCommand, dvOutput(w))
	}
	if len(w.boardInbox()) != 1 {
		t.Fatal("the Enter for the stop answered the card")
	}
}

// On a paused run s asks what the pause's own card asks with y: nothing goes on
// before Enter.
func TestContinueKeyAsksThePauseCard(t *testing.T) {
	paused := func(t *testing.T) *Workspace {
		w, _ := waitingConsole(t, true)
		autoRun(t, w, marshal.AwaitingUser, &marshal.Pause{Reason: "every lane is held", Code: marshal.CodeLaneAdmission, Action: marshal.PauseResume, NoticeID: "n1"})
		if text := waitingFrame(w, 120, 40); !strings.Contains(text, "every lane is held") || !strings.Contains(text, "y enter ") {
			t.Fatalf("the pause does not wait:\n%s", text)
		}
		return w
	}
	w := paused(t)
	before := w.GetUIState().LastCommand
	waitingPress(w, "s")
	if c := w.mountedConsole(); !inKeys(w) || !c.attention.dock.Asks() || w.GetUIState().LastCommand != before {
		t.Fatalf("s did not ask:\n%s", waitingFrame(w, 120, 40))
	}
	waitingPress(w, "\n")
	pumpUntil(t, w, "the answer", func() bool { return w.GetUIState().LastCommand != before })

	// Behind another card nothing is answered, and the owner is told where to go.
	w = paused(t)
	dvInbox(w, "one.example")
	waitingFrame(w, 120, 40)
	c := w.mountedConsole()
	for range 3 {
		if c.attention.dock.Target().Kind == decisionInbox {
			break
		}
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRight})
		waitingFrame(w, 120, 40)
	}
	if kind := c.attention.dock.Target().Kind; kind != decisionInbox {
		t.Fatalf("the card on screen is %q", kind)
	}
	waitingPress(w, "s")
	if c.attention.dock.Asks() || !inKeys(w) || len(w.boardInbox()) != 1 || !strings.Contains(dvOutput(w), "The run is paused.") {
		t.Fatalf("s on another card: asks %v, keys %v, says %q", c.attention.dock.Asks(), inKeys(w), dvOutput(w))
	}
}

// The requirements card says "s to type a correction", and the list of keys
// then promises nothing else.
func TestSTypesACorrectionOnTheRequirements(t *testing.T) {
	w, _ := waitingConsole(t, true)
	autoRun(t, w, marshal.Dispatching, nil)
	listed := func() bool {
		for _, row := range w.consoleKeyRows(w.mountedConsole(), w.boardV2()) {
			if row.Text == "s" || row.Hint == "s" {
				return true
			}
		}
		return false
	}
	waitingFrame(w, 120, 40)
	if !listed() {
		t.Fatal("the list of keys does not name s in Auto")
	}
	waitingRequirements(t, w, fullReqCard)
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "s to type a correction") || listed() {
		t.Fatalf("listed %v:\n%s", listed(), text)
	}
	waitingPress(w, "s")
	if w.paletteStop.command != "" || inKeys(w) {
		t.Fatalf("s asked for %q, keys %v", w.paletteStop.command, inKeys(w))
	}
}

// The classic Board's key row does not name w for the Web while the card above
// it takes w as an answer.
func TestKeyRowLeavesWToTheLimitCard(t *testing.T) {
	now := time.Now()
	limit := workerLimitDecision(limitQuestion{run: "RUN-1", task: "T1", ask: marshal.LimitAsk{ID: "1", Stage: "build", From: "codex", To: "claude", ResetAt: now.Add(time.Hour)}}, now)
	draw := func(covered bool) string {
		b := vm.Board{Decision: &limit.card}
		return StripANSI(strings.Join(renderHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), covered: covered}, b, homePrimary{}, 110, 24), "\n"))
	}
	if text := draw(false); !strings.Contains(text, "w Wait") || strings.Contains(text, "w web") || !strings.Contains(text, "s say") {
		t.Fatalf("two meanings of w:\n%s", text)
	}
	if text := draw(true); strings.Contains(text, "w web") || !strings.Contains(text, "show the card that waits") {
		t.Fatalf("under a box:\n%s", text)
	}
}
