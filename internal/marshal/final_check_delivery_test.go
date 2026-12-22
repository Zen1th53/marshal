package marshal

import (
	"strings"
	"testing"
)

// Only a standalone Manual run that its own final check stopped can be
// delivered over that check, and never in the governed edition.
func TestFinalCheckOverride(t *testing.T) {
	paused := func(code string) Run {
		r := Run{State: AwaitingUser, Settings: DefaultSettings(), Pause: &Pause{Reason: "stopped", Code: code, ResumeState: Verifying, RefusedHead: "abc", RefusedPoints: []string{"missing"}}}
		r.Settings.WorkMode = WorkModeManual
		return r
	}
	for code, refused := range map[string]bool{CodeVerificationFailed: true, CodeVerificationStopped: false, CodeVerificationTimeout: false} {
		over := paused(code).FinalCheckOverride()
		if !ManualSafeguardsOptional {
			if over != nil {
				t.Errorf("%s: the governed edition offers a delivery over the final check: %+v", code, over)
			}
			continue
		}
		if over == nil || over.Refused != refused || (over.Commit != "") != refused {
			t.Errorf("%s: override = %+v, want refused %v", code, over, refused)
		}
	}
	for name, change := range map[string]func(*Run){
		"another pause":       func(r *Run) { r.Pause.Code = CodeOperatorIntervention },
		"another stage":       func(r *Run) { r.Pause.ResumeState = Merging },
		"no pause":            func(r *Run) { r.Pause = nil },
		"still running":       func(r *Run) { r.Operation = &LifecycleOperation{} },
		"a fenced command":    func(r *Run) { r.CommandFence = "fence" },
		"Auto":                func(r *Run) { r.Settings.WorkMode = WorkModeAuto },
		"a closed run":        func(r *Run) { r.State = Closed },
		"a run that verifies": func(r *Run) { r.State = Verifying },
	} {
		r := paused(CodeVerificationFailed)
		change(&r)
		if over := r.FinalCheckOverride(); over != nil {
			t.Errorf("%s: override = %+v, want none", name, over)
		}
	}
}

// A check that was not run is not a failure: where Manual's safeguards are
// the owner's choice, its line also says the hand-in can be merged as it is.
func TestCheckNotRunLineOffersTheMerge(t *testing.T) {
	for name, task := range map[string]Task{
		"no check set": {PlanTaskID: "order-1", State: HandedIn, ResultCommit: "abc"},
	} {
		line := task.CheckNotRunLine()
		if line == "" {
			t.Fatalf("%s: no line for %+v", name, task)
		}
		if got := strings.Contains(line, "merge it as it is (/marshal merge order-1)"); got != ManualSafeguardsOptional {
			t.Errorf("%s: %q", name, line)
		}
		if refused := task.CheckMergeRefusedLine(); refused != "" {
			t.Errorf("%s: the merge the line offers is refused: %q", name, refused)
		}
	}
}
