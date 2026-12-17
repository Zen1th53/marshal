//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// The whole way of an architecture and of its revision through the Board,
// with nothing replaced: the Marshal submits the project contract, the
// owner presses o, the card prepares the review of exactly that contract,
// the browser accepts it, and the store holds it as the accepted one.
// The revision arrives while the review of the first is still open, as it
// did in the live trial, and is accepted the same way.
func TestBrowserAcceptsAnArchitectureAndItsRevisionOnTheirOwnReviews(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	if _, err := w.webBoardServer(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v2Cards.Delete(w) })
	m := w.marshalSession()
	m.mu.Lock()
	m.architectureBrowser = func(context.Context, string) error {
		t.Error("the Board opened a browser to prepare the review")
		return nil
	}
	m.mu.Unlock()

	submit := func(revision int64, supersedes store.AcceptedProjectContract, purpose, submission string) string {
		t.Helper()
		var inventory store.ProjectContractInventoryPage
		if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
			t.Fatal(err)
		}
		draft := store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: supersedes.Version, Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "wordcount-architecture", Revision: revision, Purpose: purpose, Components: []projectcontext.Component{{ID: "core", Responsibility: purpose, Paths: []string{"main.go"}}}, Invariants: []string{"none"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
		if supersedes.Version > 0 {
			draft.Contract.SupersedesDigest, draft.Contract.RevisionReason = supersedes.Digest, "the tests need a link"
		}
		return submitContractDraft(t, child, submission, draft)
	}
	accept := func(revision int64, digest, submission string) store.AcceptedProjectContract {
		t.Helper()
		rev := fmt.Sprintf("rev %d", revision)
		w.refreshGates(t.Context())
		if gates := w.ownerGates(nil); len(gates) != 1 || gates[0].contractDigest != digest {
			t.Fatalf("the card of %s is not the one waiting: %+v", rev, gates)
		}
		w.runBoardAction(t.Context(), "home.decide")
		if w.boardUI.decisionFocus != focusDecision {
			t.Fatalf("Decide did not open the card of %s: %q", rev, dvOutput(w))
		}
		pane := waitBoardPane(t, w, "the ready card of "+rev, func(p string) bool { return strings.Contains(p, paneReady) && !strings.Contains(p, panePreparing) })
		assertBrowserOnlyArchitecture(t, pane)
		if !strings.Contains(pane, rev) && !strings.Contains(pane, fmt.Sprintf("revision %d", revision)) {
			t.Fatalf("the ready card is not the card of %s:\n%s", rev, pane)
		}
		if !strings.Contains(pane, "#architecture") || strings.Contains(pane, "token=") {
			t.Fatalf("the ready card does not show a Board link:\n%s", pane)
		}
		m.mu.Lock()
		live := m.architecture
		m.mu.Unlock()
		if live == nil || live.SourceContractDigest != digest {
			t.Fatalf("the review behind the card of %s was built from another contract: %+v", rev, live)
		}
		_ = os.Remove(inboxPath(w.runtime.ProjectRoot(), "marshal"))
		status, result := submitBrowserArchitectureAccept(t, live.URL)
		if status != http.StatusOK || string(result["approved"]) != "true" {
			t.Fatalf("browser approval of %s: status %d, result %v", rev, status, result)
		}
		want := fmt.Sprintf("contract_id=wordcount-architecture; revision=%d; digest=%s", revision, digest)
		var inbox string
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && !strings.Contains(inbox, want); time.Sleep(20 * time.Millisecond) {
			raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal"))
			inbox = string(raw)
		}
		if !strings.Contains(inbox, want) {
			t.Fatalf("the browser review of %s accepted nothing: answer %q, inbox %q", rev, dvOutput(w), inbox)
		}
		authorizeTestMemory(t, w, cfg, true) // routed: the owner's Accept applies it
		var receipt projectContractMCPReceipt
		if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_receipt", map[string]string{"submission_id": submission}, true)), &receipt); err != nil {
			t.Fatal(err)
		}
		current, err := w.store.ReadAcceptedProjectContract(t.Context(), w.runtime.ProjectContractBinding())
		if err != nil || !receipt.Accepted || !receipt.Current || current.Digest != digest || current.Contract.Revision != revision {
			t.Fatalf("%s is not the accepted architecture after the browser's Accept: %+v %+v %v", rev, receipt, current, err)
		}
		w.closeDecisionFocus()
		return current
	}

	first := accept(1, submit(1, store.AcceptedProjectContract{}, "Count words", "rev-1"), "rev-1")
	// The review of revision 1 is still open when revision 2 arrives.
	m.mu.Lock()
	open := m.architecture
	m.mu.Unlock()
	if open == nil {
		t.Fatal("the review of revision 1 closed by itself; the trial's case needs it open")
	}
	select {
	case <-open.Done:
		t.Fatal("the review of revision 1 closed by itself; the trial's case needs it open")
	default:
	}
	accept(2, submit(2, first, "Count words, with tests", "rev-2"), "rev-2")
}
