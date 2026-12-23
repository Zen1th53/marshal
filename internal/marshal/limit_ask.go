package marshal

import (
	"strings"
	"time"
)

// The owner's answers to a LimitAsk.
const (
	LimitMove = "move"
	LimitWait = "wait"
	LimitStop = "stop"
)

// LimitAsk is what a Manual run asks when the provider or model of a step has
// no limit left. Nothing moves until the owner answers it.
type LimitAsk struct {
	ID         string
	Unreadable bool `json:",omitempty"` // the reset passed without a usage reading
	// Stage is the Manual step that stopped and that the answer starts again.
	Stage     string
	From      string
	FromModel string `json:",omitempty"`
	// To is where the step can go now, "" when nothing else can take it. The
	// same provider as From with another model is a change of model.
	To      string `json:",omitempty"`
	ToModel string `json:",omitempty"`
	// ResetAt is when the limit is back, zero when the provider did not say.
	ResetAt time.Time
	AskedAt time.Time
	// Commit is the hand-in a review was asked for.
	Commit string `json:",omitempty"`
	Answer string `json:",omitempty"`
}

func (a LimitAsk) build() bool { return a.Stage == "build" || strings.HasPrefix(a.Stage, "build.") }

// WaitedStage is the step that starts by itself after the reset. A merge or a
// close stopped at its final check: only that check starts again, and what it
// lets through stays the owner's to deliver.
func (a LimitAsk) WaitedStage() string {
	if a.build() || a.Stage == "review" {
		return a.Stage
	}
	return "check"
}

// Step names the work the question is about: "build of T-1", "final check".
func (a LimitAsk) Step(task string) string {
	switch {
	case a.build():
		return "build of " + task
	case a.Stage == "review":
		return "review of " + task
	}
	return "final check"
}

// SameProvider reports a change of model on the provider the step is on.
func (a LimitAsk) SameProvider() bool {
	return a.To != "" && WorkerProviderID(a.To) == WorkerProviderID(a.From)
}

// OpenLimitAsk is the task's question while it still fits the task: the owner
// can have given the task to another provider or built it again meanwhile.
func (t Task) OpenLimitAsk() *LimitAsk {
	a := t.LimitAsk
	switch {
	case a == nil:
		return nil
	case a.Stage == "review":
		if t.State != HandedIn || t.ResultCommit != a.Commit {
			return nil
		}
	case WorkerProviderID(t.Worker) != WorkerProviderID(a.From):
		return nil
	case t.State != Queued && t.State != Reassigned && t.State != Returned && t.State != HandedIn:
		return nil
	}
	return a
}

// OpenLimitAsk is the question of the run's step on taskID, or of its final
// check for an empty taskID.
func (r Run) OpenLimitAsk(taskID string) *LimitAsk {
	if r.State == Closed || r.Settings.EffectiveWorkMode() != WorkModeManual {
		return nil
	}
	if taskID == "" {
		return r.LimitAsk
	}
	for _, t := range r.Tasks {
		if t.PlanTaskID == taskID {
			return t.OpenLimitAsk()
		}
	}
	return nil
}
