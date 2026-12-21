//go:build linux

package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The quota card's main button from the web runs the reassigns and the
// resume that Enter runs (TestPausedCardQuotaWithTwoTasks).
func TestWebActQuotaMoveIsTheKey(t *testing.T) {
	ran := recordStopCommands(t)
	w, _ := quotaWorkspace(t, 52)
	f := webCard(t, w)
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(f), Key: "⏎"}))
	if res.Status != "done" {
		t.Fatalf("result %+v", res)
	}
	if want := []string{"/marshal reassign T06 claude", "/marshal reassign T09 claude", "continue"}; !slices.Equal(*ran, want) {
		t.Fatalf("web ran %q, want %q", *ran, want)
	}
}

// The Web card prepares its review without opening a browser or accepting it.
func TestWebActOpensTheArchitectureReview(t *testing.T) {
	displaySeams(t, "darwin", nil)
	w, _ := receiptTestWorkspace(t, "web-open-review")
	contract := walkContract()
	w.gateContractSource = func(context.Context) (*gateContract, error) { return contract, nil }
	start := architectureContractReviewStart
	t.Cleanup(func() { architectureContractReviewStart = start })
	t.Cleanup(w.Close)
	architectureContractReviewStart = func(_ *Workspace, _ context.Context, _ *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
		return &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: make(chan struct{}), SourceContractDigest: digest}, nil
	}
	w.marshalSession().architectureBrowser = func(context.Context, string) error {
		t.Error("the Web card launched a browser")
		return nil
	}
	// The stubs are in place before the gates are read: in the governed
	// edition reading them starts preparing the review in the background.
	w.refreshGates(t.Context())
	f := webCard(t, w)
	if f.Decision == nil || f.Decision.Kind != decisionArchitecture {
		t.Fatalf("card %+v", f.Decision)
	}
	// Since v0.9.2 the card's one action is o ("The terminal card opens
	// Architecture in the Web Board with o or Enter"); on the Web it is the
	// architecture.open choice.
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(f), Key: "o"}))
	if res.Status != "started" {
		t.Fatalf("result %+v", res)
	}
	assertNoArchitectureResultLink(t, res)
	chatWaitFor(t, "the bound review", func() bool {
		return w.architectureGateLink(ownerGate{contractDigest: contract.Digest}) == architectureReviewFixtureURL
	})
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, "token=") {
			t.Fatalf("the review link reached Activity: %q", n.Text)
		}
	}
	// Enter is not on the card: the page cannot accept for the owner, on
	// the card as it is now (refused, not stale).
	if r := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "⏎"})); r.Status != "refused" {
		t.Fatalf("Enter on the architecture card: %+v", r)
	}
	// Nor can a typed accept that the card never offered.
	accept := namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "o"})
	accept.Choice = "architecture.accept"
	if r := w.webBoardAct(t.Context(), accept); r.Status != "refused" {
		t.Fatalf("accept on the architecture card: %+v", r)
	}
	// An open bound to a revision the card no longer has is stale.
	old := namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "o"})
	old.Revision += ":before"
	if r := w.webBoardAct(t.Context(), old); r.Status != "stale" {
		t.Fatalf("open on an old revision: %+v", r)
	} else {
		assertNoArchitectureResultLink(t, r)
	}
}

// With no card on screen, "Retry <task>" is offered only while r would
// retry a stuck task, and a click (confirmed) is r then Enter: the retry
// in a fresh session through boardRetry, as the keys run it.
