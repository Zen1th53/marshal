package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestLiveChatQuestionWinsArchitecture(t *testing.T) {
	in := flowIn{chatAsked: true, v: boardVisual{gates: []ownerGate{{kind: decisionArchitecture, title: "waits for your Accept"}}}}
	n := flowNowLine(in)
	if !n.ChatAsked || n.FromYou != vm.ChatAskedLine {
		t.Fatalf("question hidden by architecture: %+v", n)
	}
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.gates.contract = &gateContract{ID: "architecture", Revision: 1}
	b := vm.Board{NowLine: vm.NowLine{ChatAsked: true, FromYou: vm.ChatAskedLine}}
	in.v.gates = w.flowInputs().v.gates
	w.collectV2CardsFrom(&b, in)
	if b.Decision != nil && b.Decision.Kind == decisionArchitecture {
		t.Fatal("architecture card hides chat question")
	}
	if !webboard.FromBoard(b).NowLine.ChatAsked {
		t.Fatal("web lost chat question")
	}
}

func TestLiveArchitectureRequestIsBeingAnswered(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.state.Goal = model.GoalContract{ID: "goal"}
	w.gates.contract = &gateContract{ID: "architecture", Revision: 1}
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Revision: 1, Answering: true}}
	w.milestone.Store(&planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "the architecture is ready for you to accept in the browser", OwnerTurn: true}})
	in := w.flowInputs()
	if got := flowNowLine(in); !strings.Contains(got.Marshal, "answering your request") || !got.FromYouOK {
		t.Fatalf("unanswered request: %+v", got)
	}
	if d, ok := w.v2DecisionNow(time.Now()); ok && d.kind == decisionArchitecture {
		t.Fatal("accept offered while Marshal answers")
	}
}

func TestLiveNowTimerRestartsForState(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	oldClock := boardNow
	boardNow = func() time.Time { return now }
	t.Cleanup(func() { boardNow = oldClock })
	w.state.Goal = model.GoalContract{ID: "goal"}
	w.milestone.Store(&planningMark{PlanningMilestone: app.PlanningMilestone{Step: 2, Now: "reading the code"}, Since: now})
	_ = w.flowInputs()
	now = now.Add(7 * time.Minute)
	if got := flowDoing(w.flowInputs()); !strings.Contains(got, "7m") {
		t.Fatalf("unchanged state lost elapsed: %s", got)
	}
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Revision: 1, Accepted: true}}
	if got := flowDoing(w.flowInputs()); !strings.Contains(got, "planning the tasks") || strings.Contains(got, "7m") {
		t.Fatalf("stale state/time: %s", got)
	}
}

func TestLiveNowTimerRestartsForRevision(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	oldClock := boardNow
	boardNow = func() time.Time { return now }
	t.Cleanup(func() { boardNow = oldClock })
	w.state.Goal = model.GoalContract{ID: "goal"}
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Revision: 1}}
	w.milestone.Store(&planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "the architecture is ready for you to accept in the browser", OwnerTurn: true}, Since: now})
	_ = w.flowInputs()
	now = now.Add(26 * time.Minute)
	if got := flowDoing(w.flowInputs()); !strings.Contains(got, "26m") {
		t.Fatalf("unchanged proposal lost elapsed: %s", got)
	}
	w.arch.snap.Status.Revision = 2
	if got := flowDoing(w.flowInputs()); strings.Contains(got, "26m") {
		t.Fatalf("revised proposal kept stale timer: %s", got)
	}
}

func TestLiveStoppedCardCarriesActivityCause(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.state.Marshal = newMarshalPanel("run-1", "codex", marshal.Run{State: marshal.Dispatching}, "The run stopped unexpectedly.")
	w.state.Marshal.Stopped = true
	cause := "Marshal model turn: exit status 1: provider failed\nstderr: connection closed"
	w.addNote("Marshal run stopped: wrong run\nRun: run-other\n", true)
	if z, _ := w.v2PauseNow(time.Now()); z.detail != "" {
		t.Fatalf("used another run's cause: %s", z.detail)
	}
	w.addNote("Marshal run stopped: "+cause+"\nRun: run-1\n", true)
	z, ok := w.v2PauseNow(time.Now())
	if !ok || z.detail != cause {
		t.Fatalf("recorded cause lost: %+v", z)
	}
	found := false
	for _, a := range z.card.Actions {
		if a.Key == "d" {
			found = true
		}
	}
	if !found {
		t.Fatal("no Raw error action")
	}
}

// TestBoardWithoutVitalsWhenStatusCarriesThem: with the vitals row on the
// tmux status line the Home screen keeps the same header on its first row.
func TestBoardWithoutVitalsWhenStatusCarriesThem(t *testing.T) {
	oldClock := boardNow
	boardNow = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC) }
	t.Cleanup(func() { boardNow = oldClock })
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	w.workDir = t.TempDir()
	w.homeBoard = true
	th := NewTheme(ThemeNoColor, true, false)
	w.theme = th
	with, _, _ := w.boardFrameVitals(w.state, th, nil, 120, 40, false)
	without, _, _ := w.boardFrameVitals(w.state, th, nil, 120, 40, true)
	if len(with) != 40 || len(without) != 40 {
		t.Fatalf("rows %d/%d", len(with), len(without))
	}
	// The home screen has no vitals row of its own: its header is on top
	// either way. The provider probe can finish between the two frames and
	// turn CHECKING into YOUR TURN, so only the header's place is compared.
	if top := StripANSI(with[0]); !strings.HasPrefix(strings.TrimSpace(top), "MARSHAL ·") || !strings.HasPrefix(strings.TrimSpace(StripANSI(without[0])), "MARSHAL ·") {
		t.Fatalf("the home's header is not on top:\n%q\n%q", top, StripANSI(without[0]))
	}
}
