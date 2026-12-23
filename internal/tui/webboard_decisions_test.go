//go:build linux

package tui

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webChoice is f's typed choice with id and value, failing when absent.
func webChoice(t *testing.T, f webboard.Frame, id, value string) webboard.Choice {
	t.Helper()
	if f.Decision == nil {
		t.Fatalf("no decision card: %+v", f.Paused)
	}
	for _, c := range f.Decision.Choices {
		if c.ID == id && c.Value == value {
			return c
		}
	}
	t.Fatalf("no choice %s/%s in %+v", id, value, f.Decision.Choices)
	return webboard.Choice{}
}

func heldChangeBoard(t *testing.T) (*Workspace, *fakeChatTransport) {
	t.Helper()
	w, tr := changeChatWorkspace(t, []taskSpec{{"a", marshal.Queued}})
	t.Cleanup(func() { v2Cards.Delete(w) })
	hp, _ := parseMarshalProposal(holdProposalLine(`["a"]`, "switch to OAuth"))
	w.applyHold(hp)
	if !w.marshalSession().isHeldFor("run", "a") {
		t.Fatal("task a was not held")
	}
	return w, tr
}

// The change card's k is "keep the current goal" by its typed id, never the
// page's local comment button, and keeping releases the hold.
func TestChangeKeepActionUsesDecisionID(t *testing.T) {
	w, tr := heldChangeBoard(t)
	f := webCard(t, w)
	keep := webChoice(t, f, "change.keep", "")
	if keep.Key != "k" || keep.Local {
		t.Fatalf("keep choice %+v", keep)
	}
	if res := webDecideNow(t, w, f, "change.keep", "", func(a *webboard.Action) { a.Revision = "change:other" }); res.Status != "stale" || !w.marshalSession().isHeldFor("run", "a") {
		t.Fatalf("stale revision: %+v", res)
	}
	if res := webDecideNow(t, w, f, "change.keep", "", nil); res.Status != "done" {
		t.Fatalf("keep: %+v", res)
	}
	if w.currentChange() != nil || w.marshalSession().isHeldFor("run", "a") {
		t.Fatal("keep did not close the card and release the hold")
	}
	chatWaitFor(t, "the keep message", func() bool { return len(tr.sentTurns()) == 1 })
	if got := tr.sentTurns(); got[0] != "keep the current goal" {
		t.Fatalf("sent %q", got)
	}
}

// A requirements edit names its line and the card revision it was made on;
// the edit moves the revision, so the same view cannot edit twice.
func TestRequirementsEditVersioned(t *testing.T) {
	w, _, tr := boardWithNativeChat(t)
	t.Cleanup(func() { v2Cards.Delete(w) })
	p, err := parseMarshalProposal(reqProposalLine(exampleReqCard))
	if err != nil {
		t.Fatal(err)
	}
	w.openRequirements(p)
	f := webCard(t, w)
	if f.Decision.Kind != decisionRequirements {
		t.Fatalf("card %+v", f.Decision)
	}
	for name, edit := range map[string]func(*webboard.Action){
		"no line":      func(a *webboard.Action) { a.Text = "x" },
		"bad line":     func(a *webboard.Action) { a.Line, a.Text = "z", "x" },
		"no text":      func(a *webboard.Action) { a.Line = "c" },
		"control char": func(a *webboard.Action) { a.Line, a.Text = "c", "a\x07b" },
	} {
		if res := webDecideNow(t, w, f, "requirements.edit", "", edit); res.Status != "refused" {
			t.Errorf("%s: %+v", name, res)
		}
	}
	res := webDecideNow(t, w, f, "requirements.edit", "", func(a *webboard.Action) { a.Line, a.Text = "c", "from dev, lands on main" })
	if res.Status != "done" {
		t.Fatalf("edit: %+v", res)
	}
	chatWaitFor(t, "the edit", func() bool { return len(tr.sentTurns()) == 1 })
	if got := tr.sentTurns()[0]; got != "edit c: from dev, lands on main" {
		t.Fatalf("sent %q", got)
	}
	next := webCard(t, w)
	if next.Decision.Revision == f.Decision.Revision {
		t.Fatal("the edit did not move the card revision")
	}
	// The same view again, its revision with a fresh card id: refused.
	res = webDecideNow(t, w, next, "requirements.edit", "", func(a *webboard.Action) { a.Line, a.Text, a.Revision = "d", "again", f.Decision.Revision })
	if res.Status != "stale" || len(tr.sentTurns()) != 1 {
		t.Fatalf("stale edit: %+v sent %q", res, tr.sentTurns())
	}
	if res := webDecideNow(t, w, next, "requirements.edit", "", func(a *webboard.Action) { a.Line, a.Text = "d", "go test ./..." }); res.Status != "done" {
		t.Fatalf("second edit: %+v", res)
	}
}

// The plan approval is the From-you card's allow choice, bound to the exact
// plan revision the page showed: a page that showed an older plan is stale,
// and a card built for an older plan is refused before anything is approved.
func TestPlanApproveBindsShownRevision(t *testing.T) {
	if !ownerPlanGate {
		t.Skip("the shipped build has no owner plan gate")
	}
	w, _, tr := boardWithNativeChat(t)
	t.Cleanup(func() { v2Cards.Delete(w) })
	w.planSource = fakePlanSource{}
	w.setMarshalPanel(draftingPanel("awaiting plan approval; /marshal approve"))
	f := webCard(t, w)
	if f.Decision.Kind != decisionPlan || f.Decision.Plan == nil || len(f.Decision.Plan.Tasks) != 1 || f.Decision.Plan.Tasks[0].ID != "hello-cli" {
		t.Fatalf("plan card %+v", f.Decision)
	}
	approve := webChoice(t, f, fromYouChoice, "allow")
	if approve.Label != "Approve the plan" || webChoice(t, f, fromYouChoice, "deny").Label != "Not now" {
		t.Fatalf("choices %+v", f.Decision.Choices)
	}
	// Since 0.9.14 the revision is key:digest:binding (CHANGELOG 0.9.14 "A paused
	// run resumes in one step ... each act on exactly the card you see"); a
	// plain plan card has an empty binding, so the digest is the middle field.
	if !strings.HasSuffix(f.Decision.Revision, ":"+f.Decision.Plan.Digest+":") {
		t.Fatalf("revision %q does not carry the plan digest %q", f.Decision.Revision, f.Decision.Plan.Digest)
	}
	// The plan changes after the page drew it: the revision moves, so the
	// page's choice is stale, and so is the card it was built from.
	p := draftingPanel("awaiting plan approval; /marshal approve")
	p.run.Tasks[0].Checks = []marshal.Check{{Command: "go test ./..."}}
	w.setMarshalPanel(p)
	now := webCard(t, w)
	if now.Decision.Plan.Digest == f.Decision.Plan.Digest || now.Decision.Revision == f.Decision.Revision {
		t.Fatal("a changed plan kept its digest")
	}
	if got := now.Decision.Plan.Tasks[0].Checks; !slices.Equal(got, []string{"go test ./..."}) {
		t.Fatalf("exact checks %q", got)
	}
	if res := webDecideNow(t, w, now, fromYouChoice, "allow", func(a *webboard.Action) { a.Revision = f.Decision.Revision }); res.Status != "stale" {
		t.Fatalf("old revision: %+v", res)
	}
	old, ok := w.v2DecisionNow(boardNow())
	if !ok {
		t.Fatal("no plan card")
	}
	old.card.Plan = &vm.PlanPreview{Digest: f.Decision.Plan.Digest}
	if _, err := w.decidePlanFromYou(t.Context(), old, true); !errors.Is(err, errPlanCardChanged) {
		t.Fatalf("a card of an older plan: %v", err)
	}
	if len(tr.sentTurns()) != 0 {
		t.Fatalf("nothing is said to the chat: %q", tr.sentTurns())
	}
	// Not now sets the card aside; its one action brings it back.
	if res := webDecideNow(t, w, now, fromYouChoice, "deny", nil); res.Status != "done" {
		t.Fatalf("not now: %+v", res)
	}
	aside := webCard(t, w)
	webChoice(t, aside, showDeliveryChoice, "")
}

// For each card kind, a stale revision, a stale card, a choice the card does
// not offer and a page-only choice are refused before anything runs.
func TestDecisionAuthorityAndRevisionMatrix(t *testing.T) {
	cases := []struct {
		name   string
		board  func(t *testing.T) *Workspace
		id, v  string
		intact func(w *Workspace) bool
	}{
		{"change", func(t *testing.T) *Workspace { w, _ := heldChangeBoard(t); return w }, "change.apply", "",
			func(w *Workspace) bool { c := w.currentChange(); return c != nil && !c.applying }},
		{"requirements", func(t *testing.T) *Workspace { return reqBoard(t) }, "requirements.confirm", "",
			func(w *Workspace) bool { return w.currentReq() != nil }},
		{"ask", func(t *testing.T) *Workspace { return askBoard(t) }, "card.choose", "ask:1",
			func(w *Workspace) bool { return w.currentAsk() != nil }},
		{"guard", func(t *testing.T) *Workspace { return guardBoard(t, false) }, "card.choose", "guard:K",
			func(w *Workspace) bool { return w.guard.alert != nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := c.board(t)
			t.Cleanup(func() { v2Cards.Delete(w) })
			f := webCard(t, w)
			webChoice(t, f, c.id, c.v)
			for name, tc := range map[string]struct {
				edit func(*webboard.Action)
				want string
			}{
				"stale revision": {func(a *webboard.Action) { a.Revision += ":old" }, "stale"},
				"stale card":     {func(a *webboard.Action) { a.Card = "decision:000" }, "stale"},
				"not offered":    {func(a *webboard.Action) { a.Choice = "plan.approve" }, "refused"},
				"other value":    {func(a *webboard.Action) { a.Value = "ask:99" }, "refused"},
			} {
				if res := webDecideNow(t, w, f, c.id, c.v, tc.edit); res.Status != tc.want {
					t.Errorf("%s: %+v", name, res)
				}
				if !c.intact(w) {
					t.Fatalf("%s ran the choice", name)
				}
			}
			if res := webDecideNow(t, w, f, c.id, c.v, nil); res.Status == "stale" {
				t.Fatalf("current choice: %+v", res)
			}
		})
	}
	// A page-only choice is never run by the Board.
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	f := webboard.Frame{Decision: &webboard.Decision{Kind: decisionPlan, Revision: "r", Choices: []webboard.Choice{{ID: "plan.comment", Local: true}}}}
	if res := w.webDecide(f, webboard.Action{Choice: "plan.comment", Revision: "r"}); res.Status != "refused" {
		t.Fatalf("local choice: %+v", res)
	}
}

// Requests using the removed key action cannot change the card.
func TestLegacyKeysAreRefused(t *testing.T) {
	w, _ := heldChangeBoard(t)
	res := w.webBoardAct(t.Context(), webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "k"})
	if res.Status != "refused" || w.currentChange() == nil {
		t.Fatalf("legacy key: %+v", res)
	}
}

func TestWebInboxChoiceRejectsHiddenInbox(t *testing.T) {
	for _, overlay := range []string{"host", "memory", "provider", "verification", "security", "plan", "architecture"} {
		t.Run(overlay, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			t.Cleanup(w.Close)
			t.Cleanup(func() { v2Cards.Delete(w) })
			w.permissions.inbox = []permission.Request{{Kind: "network", Object: "example.org", RunID: "R-1", TaskID: "T03"}}
			f := webCard(t, w)
			if f.Decision == nil {
				t.Fatal("no inbox card")
			}
			flags := map[string]*atomic.Bool{"host": &w.hostView, "memory": &w.memView, "provider": &w.provView, "verification": &w.verView, "security": &w.secView, "plan": &w.planView, "architecture": &w.archView}
			flags[overlay].Store(true)
			res := w.webInboxChoice(f.Decision, webboard.Choice{Value: "allow", Label: "allow"}, webboard.Action{})
			if res.Status != "stale" || w.inboxView.Confirming() || len(w.boardInbox()) != 1 {
				t.Fatalf("hidden inbox: %+v", res)
			}
		})
	}
}

func TestWebInboxToolReason(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web")
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	client := &toolCardClient{}
	w.executionClient = client
	w.attached.tools = []permission.Request{{Kind: "marshal-tool", Object: "read", ApprovalBinding: "ask-1"}}
	w.screen = nil // the host serving the Web has no terminal
	f := webCard(t, w)
	webChoice(t, f, fromYouChoice, "deny")
	webChoice(t, f, "inbox.return", "")
	result := webDecideNow(t, w, f, "inbox.return", "", nil)
	if result.Confirm == nil || !result.Confirm.Text || len(client.commands) != 0 {
		t.Fatalf("expected a reason prompt before denial: %+v", result)
	}
	const reason = "Use the notes folder instead"
	result = webDecideNow(t, w, f, "inbox.return", "", func(a *webboard.Action) {
		a.Confirmed, a.Text = true, reason
	})
	want := control.AnswerPermission{ID: "ask-1", Reason: reason}
	if result.Status != "done" || len(client.commands) != 1 || client.commands[0].Operation != want {
		t.Fatalf("expected one denial with the reason: %+v, %+v", result, client.commands)
	}
}
