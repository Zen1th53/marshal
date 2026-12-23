//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Marshal carries an Auto run out by itself from the first dispatch to the last
// check. A pause, a plan that waits, the end and Manual are the owner's.
func TestWhenAnAutoRunGoesOnByItself(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	show := func(state marshal.RunState, mode marshal.WorkMode, pause *marshal.Pause) bool {
		p := *w.marshalPanel()
		p.run.State, p.run.Settings.WorkMode, p.run.Pause = state, mode, pause
		w.setMarshalPanel(&p)
		return w.runGoesOn()
	}
	for state, want := range map[marshal.RunState]bool{
		marshal.Dispatching: true, marshal.Reviewing: true, marshal.Merging: true, marshal.Verifying: true,
		marshal.Drafting: false, marshal.Approved: false, marshal.AwaitingUser: false, marshal.Closed: false,
	} {
		if got := show(state, marshal.WorkModeAuto, nil); got != want {
			t.Errorf("Auto, %s: goes on = %v", state, got)
		}
		if show(state, marshal.WorkModeManual, nil) {
			t.Errorf("Manual, %s: goes on by itself", state)
		}
		if show(state, marshal.WorkModeAuto, &marshal.Pause{}) {
			t.Errorf("paused, %s: goes on by itself", state)
		}
	}
	w.setMarshalPanel(nil)
	if w.runGoesOn() {
		t.Error("goes on without a run")
	}
}

// "Continue planning" is not said while requirements that came after the goal
// wait for the owner, nor again after the plan came.
func TestWhenPlanningNeedsNoReminder(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	goal := time.Now()
	drafted := func(yes bool) func() bool { return func() bool { return yes } }
	if w.planningGoesOn(goal, drafted(false)) {
		t.Error("nothing came yet, and no reminder is sent")
	}
	if got := w.planningGoesOn(goal, drafted(true)); got != w.architectureSubmitted() {
		t.Errorf("the plan came: %v", got)
	}
	card := func(at time.Time) {
		w.req.mu.Lock()
		w.req.card = &reqCard{At: at}
		w.req.mu.Unlock()
	}
	card(goal.Add(-time.Minute))
	if w.planningGoesOn(goal, drafted(false)) {
		t.Error("requirements of an earlier goal hold the reminder back")
	}
	card(goal.Add(time.Second))
	if !w.planningGoesOn(goal, drafted(false)) {
		t.Error("reminded while the owner has requirements to answer")
	}
}
