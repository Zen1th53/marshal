//go:build !governed

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// pausedFinalCheckBoard is a Manual run whose only task is merged and which
// stopped at z after its final check.
func pausedFinalCheckBoard(t *testing.T, z marshal.Pause) *Workspace {
	t.Helper()
	w, rt := receiptTestWorkspace(t, "manual-final-check")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Verify the docs"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-final-check", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	z.NoticeID = "notice-final-check"
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.AwaitingUser, Pause: &z, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Merged}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, "RUN-final-check", run)
	return w
}

func refusedFinalCheck() marshal.Pause {
	return marshal.Pause{Reason: marshal.VerificationNotAccepted + ": the usage example is missing", Resolutions: []string{"correct the result"}, Code: marshal.CodeVerificationFailed,
		Action: marshal.PauseResume, ResumeState: marshal.Verifying, RefusedHead: "abc123", RefusedPoints: []string{"the usage example is missing"}}
}

// After a refused final check "deliver the run" is carried out from the chat,
// and the Boards say it can be.
func TestManualRefusedFinalCheckCanBeDelivered(t *testing.T) {
	w := pausedFinalCheckBoard(t, refusedFinalCheck())
	for words, command := range map[string]string{"deliver the run": "/marshal close", "run the final check": "/marshal check"} {
		s, ok := parseManualSentence(words)
		if !ok {
			t.Fatalf("%q is no sentence", words)
		}
		if line, refusal, handled := w.terminalSentenceCommand(t.Context(), s); !handled || refusal != "" || line != command {
			t.Errorf("%q = line %q, refusal %q, handled %v", words, line, refusal, handled)
		}
	}
	mustRunCapability(t, w, "manual/close")
	b := vm.Board{Now: time.Now()}
	w.collectV2Cards(&b)
	if b.Paused == nil || b.Paused.Kind != pauseFinalCheck || !strings.Contains(b.Paused.Will, "deliver the run") || !strings.Contains(b.Paused.Will, "did not pass") {
		t.Fatalf("paused card = %+v", b.Paused)
	}
	// The card's own answer stays the check: delivering is never the default.
	if len(b.Paused.Actions) == 0 || strings.Contains(strings.ToLower(b.Paused.Actions[0].Label), "deliver") {
		t.Fatalf("paused card actions = %+v", b.Paused.Actions)
	}
	if line, _ := fromYou(flowIn{run: w.marshalPanel().run, manual: true}); !strings.Contains(line, "deliver") {
		t.Errorf("From you = %q", line)
	}
	for _, row := range paletteRegistryRows(w) {
		if row.ID == "run.close" && !row.Disabled {
			t.Errorf("the palette still offers %q, but /marshal close delivers this run", row.Title)
		}
	}
}

// A run stopped for another reason is not offered for delivery.
func TestManualOtherPauseIsNotOfferedForDelivery(t *testing.T) {
	w := pausedFinalCheckBoard(t, marshal.Pause{Reason: "operator requested stop", Resolutions: []string{"continue"}, Code: marshal.CodeOperatorIntervention, Action: marshal.PauseResume, ResumeState: marshal.Verifying})
	for _, c := range w.webManualCapabilities(t.Context()) {
		if c.Op == "manual/close" || c.Op == "manual/check" {
			t.Errorf("a stopped run offers %s", c.Op)
		}
	}
}

// A run made of chat orders has no saved goal and so no buttons. The sentences
// its card asks for still work, and one that would end the run without
// delivering it does nothing.
func TestOrderRunIsCheckedAndDeliveredBySentence(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "manual-order-run")
	enableManualPlanningForTest(t, w)
	run := marshal.Run{State: marshal.Verifying, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "order-1", State: marshal.Merged}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, "RUN-order", run)
	for words, command := range map[string]string{"deliver the run": "/marshal close", "run the final check": "/marshal check"} {
		s, _ := parseManualSentence(words)
		if line, refusal, _ := w.terminalSentenceCommand(t.Context(), s); refusal != "" || line != command {
			t.Errorf("%q = line %q, refusal %q", words, line, refusal)
		}
	}
	run.State, run.Tasks[0].State = marshal.Dispatching, marshal.HandedIn
	seedMarshalRunForReceiptTest(t, w, "RUN-order-open", run)
	s, _ := parseManualSentence("deliver the run")
	if line, refusal, _ := w.terminalSentenceCommand(t.Context(), s); line != "" || !strings.Contains(refusal, "order-1") {
		t.Errorf("an open run: line %q, refusal %q", line, refusal)
	}
}
