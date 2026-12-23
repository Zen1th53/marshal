package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
)

// The host's "next goal" mark reaches a window that is attached to it, and a
// later mark replaces it. A window that marked the same run keeps its own time.
func TestNextGoalMarkOfTheHostReachesAWindow(t *testing.T) {
	pair := attachedWindows(t)
	window, client := pair.open(true)
	host := pair.board.workspace
	share := func() {
		t.Helper()
		host.publishHostBoardSoon()
		window.readHostView(t.Context(), client)
	}
	share()
	if mark := window.nextGoalMark(); mark != nil {
		t.Fatalf("a mark that nobody set: %+v", mark)
	}
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	for i, run := range []string{"RUN-first", "RUN-second"} {
		host.nextGoal.Store(&nextGoalMark{at: at.Add(time.Duration(i) * time.Hour), afterRun: run})
		// The host writes its view in the background.
		waitUntil(t, "the mark after "+run, func() bool { share(); m := window.nextGoalMark(); return m != nil && m.afterRun == run })
		if mark := window.nextGoalMark(); mark == nil || mark.afterRun != run || !mark.at.Equal(at.Add(time.Duration(i)*time.Hour)) {
			t.Fatalf("after %s the window has %+v", run, mark)
		}
	}
	own := &nextGoalMark{at: at.Add(-time.Hour), afterRun: "RUN-second"}
	window.nextGoal.Store(own)
	share()
	if window.nextGoalMark() != own {
		t.Fatal("the same mark was replaced")
	}
}

// The host's delivery stands once among the requests of an attached window,
// and leaves them when it is confirmed.
func TestDeliveryOfTheHostStandsAmongAWindowsRequests(t *testing.T) {
	window, _ := attachedWindows(t).open(true)
	delivery := permission.Request{Kind: permission.OwnerDeliveryKind, Object: "main", OwnerConfirmation: true, RunID: "RUN-deliver", Scope: "1 file changed", Reason: "Reviewed", Detail: "c0ffee"}
	for _, c := range []struct {
		name string
		view hostView
		want int
	}{
		{"no delivery", hostView{Host: "h"}, 0},
		{"waiting", hostView{Host: "h", RunID: delivery.RunID, Delivery: &delivery}, 1},
		{"confirmed", hostView{Host: "h", RunID: delivery.RunID, Delivery: &delivery, Confirmed: true}, 0},
	} {
		window.attached.mu.Lock()
		window.attached.view = c.view
		window.attached.mu.Unlock()
		var found []permission.Request
		for _, req := range window.pendingInboxRequests() {
			if req.Kind == permission.OwnerDeliveryKind {
				found = append(found, req)
			}
		}
		if len(found) != c.want || c.want == 1 && found[0].Key() != delivery.Key() {
			t.Errorf("%s: %+v", c.name, found)
		}
	}
}

// A written plan waits for its approval. The words of a plan that is still
// drafted, being approved or failed must not open that question, and the words
// that Marshal writes for a finished plan must not hide it.
func TestWrittenPlanWaitsForItsApproval(t *testing.T) {
	run := marshal.Run{State: marshal.Drafting, PlanID: "PLAN-1", Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Queued}, {PlanTaskID: "T02", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	written := marshalOutcomeNote(run, nil)
	if written != "plan drafted: 2 tasks" {
		t.Fatalf("a written plan says %q", written)
	}
	one := run
	one.Tasks = run.Tasks[:1]
	if note := marshalOutcomeNote(one, nil); note != "plan drafted: 1 task" {
		t.Fatalf("a plan of one task says %q", note)
	}
	empty := run
	empty.Tasks = nil
	if note := marshalOutcomeNote(empty, nil); note != "drafting" {
		t.Fatalf("without a plan: %q", note)
	}
	if planAwaitsApproval(newMarshalPanel("R", "claude", empty, "")) {
		t.Fatal("a run without tasks asks for a plan's approval")
	}
	for note, waits := range map[string]bool{
		written: true, "": true, "drafting a plan… reading": false, "approving the plan": false, "planning failed: no answer": false,
	} {
		if got := planAwaitsApproval(newMarshalPanel("R", "claude", run, note)); got != waits {
			t.Errorf("%q: waits %v", note, got)
		}
	}
	manual := run
	manual.Settings.WorkMode = marshal.WorkModeManual
	if planAwaitsApproval(newMarshalPanel("R", "claude", manual, written)) {
		t.Error("a Manual run asks for a plan's approval")
	}
}

// A run that was stopped and then closed asks for no Continue.
func TestClosedRunHasNoPauseLine(t *testing.T) {
	for state, asks := range map[marshal.RunState]bool{marshal.Dispatching: true, marshal.Merging: true, marshal.Closed: false} {
		w := emptyBoardWorkspace(t)
		run := marshal.Run{State: state, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Merged}}}
		w.setMarshalPanel(newMarshalPanel("R", "claude", run, ""))
		in := flowIn{hasRun: true, run: run, v: w.stopVisual(w.workFlowPanel(w.GetUIState()))}
		in.v.board.Run.UserPaused = true
		if line := in.pauseLine(); strings.Contains(line, "You stopped the run") != asks || !asks && line != "" {
			t.Errorf("%s: %q", state, line)
		}
		w.Close()
	}
}
