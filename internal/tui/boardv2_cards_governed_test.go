//go:build linux && governed

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Where the edition asks the owner to approve each plan, the drafted plan
// is a From-you card: Enter or y approves the plan revision painted, n sets
// it aside, and a key with nothing painted decides nothing.
func TestDecisionCardPlanApproval(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	run := marshal.Run{State: marshal.Drafting, PlanID: "PLAN-1", Settings: marshal.Settings{ReworkLimit: 2},
		Tasks: []marshal.Task{{PlanTaskID: "T01", Title: "store", Worker: "claude", State: marshal.Queued}, {PlanTaskID: "T02", Title: "view", Worker: "codex", State: marshal.Queued}}}
	w.setMarshalPanel(newMarshalPanel("R-1", "claude", run, "plan drafted"))
	d := cardsFrame(w).Decision
	if d == nil || d.Kind != "plan" || d.Title != "Approve plan" || !strings.Contains(d.Summary, "2 tasks") {
		t.Fatalf("plan card %+v", d)
	}
	if len(d.Actions) != 2 || d.Actions[0].Key != "⏎/y" || d.Actions[0].Label != "Approve the plan" || d.Actions[1].Key != "n" || d.Actions[1].Label != "Not now" {
		t.Fatalf("actions %+v", d.Actions)
	}
	if !fromYouCard(d) || d.Plan == nil || !strings.HasSuffix(d.Revision, ":"+d.Plan.Digest+":"+d.Binding) {
		t.Fatalf("not a From-you card bound to the plan digest: %+v", d)
	}
	// No card was painted: Enter decides nothing.
	w.boardUI.decisionRev = ""
	if !w.handleV2CardKey(KeyEvent{Type: KeyEnter}) || !strings.Contains(lastOutput(w), "The Board changed") {
		t.Fatalf("a key with no painted card was not refused: %q", lastOutput(w))
	}
	// A card painted for another revision is refused too.
	w.boardUI.decisionRev = d.Revision + "x"
	if !w.handleV2CardKey(KeyEvent{Type: KeyEnter}) || !strings.Contains(lastOutput(w), "The Board changed") {
		t.Fatalf("a changed card was not refused: %q", lastOutput(w))
	}
	// Not now sets it aside; its one action brings it back.
	w.answerFromYouKey(KeyEvent{Type: KeyRune, Rune: 'n'}, d.Revision)
	aside := cardsFrame(w).Decision
	if aside == nil || len(aside.Actions) != 1 || aside.Actions[0].Label != "Show plan approval" {
		t.Fatalf("set-aside card %+v", aside)
	}
	w.answerFromYouKey(KeyEvent{Type: KeyEnter}, aside.Revision)
	if back := cardsFrame(w).Decision; back == nil || back.Actions[0].Label != "Approve the plan" {
		t.Fatalf("the card did not come back: %+v", back)
	}
}
