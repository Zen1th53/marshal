//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// reviewRules are the rules a review page lists (its architecture's
// constraints), as the owner reads them.
func reviewRules(t *testing.T, state map[string]any) []string {
	t.Helper()
	graph, _ := state["architecture"].(map[string]any)
	list, _ := graph["constraints"].([]any)
	rules := make([]string, 0, len(list))
	for _, v := range list {
		text, _ := v.(string)
		rules = append(rules, text)
	}
	return rules
}

func hasRule(rules []string, want string) bool {
	for _, rule := range rules {
		if rule == want {
			return true
		}
	}
	return false
}

// The owner confirms a memory record while the revision whose rule restates
// it waits for Accept. Before the fix the open page kept "Suggested (not
// confirmed)", its Accept applied the draft from before the confirmation, and
// the accepted architecture carried the rule as suggested with the record as
// context only. Now the waiting revision picks the confirmation up: the page
// that shows the older draft is refused, the reopened page shows the rule as
// confirmed, its Accept applies, and the accepted contract holds the rule as
// confirmed and binding.
func TestConfirmedRuleBindsWaitingRevision(t *testing.T) {
	rt, ctx := memoryOperatorRuntime(t)
	s := rt.Store()
	if err := s.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	const rule = "Every public function has a docstring"
	const launch = "launch-1"
	rec := ownerTestMemory(t, rt, "MEM-agent-doc", func(m *model.MemoryRecordV2) {
		m.Title = "Docstring convention"
		m.Body = "Function names are snake_case and every public function has a docstring."
	})
	project := rt.ProjectContractBinding()
	audience, err := rt.projectContractOwnerAudience(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, inventory, err := s.ProjectContractInventory(ctx, project, audience)
	if err != nil {
		t.Fatal(err)
	}
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: project, ID: "marshal-project-architecture", Revision: 1, Purpose: "Plan with the owner",
		Components: []projectcontext.Component{{ID: "core", Responsibility: "Core", Paths: []string{"src"}}},
		Invariants: []string{"Owner accepts in the browser", rule}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory}
	sub := store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: 0, Contract: c}
	if _, _, err = s.AdmitMCPProjectContract(ctx, store.MCPProposal{ID: "mcp:first", Launch: launch, Owner: "owner", Provider: "claude", Submission: "first"}, sub); err != nil {
		t.Fatal(err)
	}
	drafted, found, err := s.ReadPendingProjectContract(ctx, project, launch)
	if err != nil || !found {
		t.Fatalf("no revision waits for Accept: %v %v", found, err)
	}

	// The workspace's side of the browser Accept: the instruction is bound to
	// the exact contract the page shows, and the Accept is applied at once.
	// The review runs Accepted on its own goroutine once the Accept is saved.
	type applyResult struct {
		applied bool
		err     error
	}
	accepts, results := 0, make(chan applyResult, 4)
	hooks := ArchitectureReviewHooks{
		BeforeAccept: func(ctx context.Context, state json.RawMessage) error {
			var shown struct {
				Architecture struct {
					Source struct {
						Digest string `json:"digest"`
					} `json:"source_contract"`
				} `json:"architecture"`
			}
			if err := json.Unmarshal(state, &shown); err != nil {
				return err
			}
			pending, found, err := s.ReadPendingProjectContract(ctx, project, launch)
			if err != nil {
				return err
			}
			if !found || pending.Digest != shown.Architecture.Source.Digest {
				return errors.New("the page is behind the waiting revision")
			}
			accepts++
			_, err = s.RecordProjectContractBrowserAcceptance(ctx, project, "session", pending.Launch, fmt.Sprintf("browser:test-accept-%d", accepts), pending.Digest, time.Now().UTC())
			return err
		},
		Accepted: func(json.RawMessage) {
			applied, err := rt.ApplyOwnerAcceptedProjectContract(ctx)
			results <- applyResult{applied, err}
		},
	}

	page, used, err := rt.StartArchitectureReviewFromContract(ctx, "", "session", launch, hooks)
	if err != nil || !used || page == nil {
		t.Fatalf("the waiting revision did not open for review: used=%v err=%v", used, err)
	}
	t.Cleanup(func() { _ = page.Close() })
	t.Run("a suggested rule waits for Accept", func(t *testing.T) {
		if page.SourceContractDigest != drafted.Digest {
			t.Fatalf("the page shows %s, the waiting draft is %s", page.SourceContractDigest, drafted.Digest)
		}
		rules := reviewRules(t, architectureServerGET(t, page))
		if !hasRule(rules, projectcontext.SuggestedPrefix+rule) || !hasRule(rules, "Owner accepts in the browser") {
			t.Fatalf("the rule restating an unconfirmed record is not listed as suggested: %q", rules)
		}
	})

	confirmed, err := rt.CommandConfirmMemory(ctx, ownerEnvelope(rt, rec, "confirm-rule"), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Category: model.MemoryCategoryDecision})
	if err != nil || confirmed.Authority != string(model.AuthorityOperator) {
		t.Fatalf("the owner's confirmation: %+v %v", confirmed, err)
	}

	t.Run("the page from before the confirmation cannot be accepted", func(t *testing.T) {
		if _, err := page.Accept(ctx); err == nil {
			t.Fatal("the Accept of a page that still lists the rule as suggested was taken")
		}
		if accepts != 0 || len(results) != 0 {
			t.Fatalf("something was accepted from the older page: accepts=%d applies=%d", accepts, len(results))
		}
		if _, err := s.ReadAcceptedProjectContract(ctx, project); !errors.Is(err, projectcontext.ErrReviewPending) {
			t.Fatalf("a contract became active: %v", err)
		}
	})
	if err := page.Close(); err != nil {
		t.Fatal(err)
	}

	waiting, found, err := s.ReadPendingProjectContract(ctx, project, launch)
	if err != nil || !found {
		t.Fatalf("no revision waits after the confirmation: %v %v", found, err)
	}
	if waiting.Digest == drafted.Digest || waiting.Revision != drafted.Revision {
		t.Fatalf("the waiting revision did not pick up the confirmation: drafted %s, waiting %s rev %d", drafted.Digest, waiting.Digest, waiting.Revision)
	}

	page, used, err = rt.StartArchitectureReviewFromContract(ctx, "", "session", launch, hooks)
	if err != nil || !used || page == nil {
		t.Fatalf("the refreshed revision did not open for review: used=%v err=%v", used, err)
	}
	t.Cleanup(func() { _ = page.Close() })
	t.Run("the page shows the refreshed revision before Accept", func(t *testing.T) {
		if page.SourceContractDigest != waiting.Digest {
			t.Fatalf("the page shows %s, the waiting revision is %s", page.SourceContractDigest, waiting.Digest)
		}
		rules := reviewRules(t, architectureServerGET(t, page))
		if !hasRule(rules, rule) || hasRule(rules, projectcontext.SuggestedPrefix+rule) {
			t.Fatalf("the confirmed rule is still listed as suggested: %q", rules)
		}
	})

	var acceptedState json.RawMessage
	t.Run("Accept applies", func(t *testing.T) {
		acceptedState, err = page.Accept(ctx)
		if err != nil {
			t.Fatalf("the Accept of the refreshed revision was refused: %v", err)
		}
		select {
		case got := <-results:
			if !got.applied || got.err != nil || accepts != 1 {
				t.Fatalf("the owner's Accept did not apply: applied=%v err=%v accepts=%d", got.applied, got.err, accepts)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the owner's Accept was saved but never applied")
		}
	})

	t.Run("the accepted contract holds the rule as confirmed and binding", func(t *testing.T) {
		accepted, err := s.ReadAcceptedProjectContract(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		// The owner accepted exactly what the page showed: no re-base at Accept.
		if accepted.Digest != waiting.Digest || accepted.Contract.Revision != 1 {
			t.Fatalf("the active contract is not the one the page showed: %s, page %s", accepted.Digest, waiting.Digest)
		}
		if !hasRule(accepted.Contract.Invariants, rule) {
			t.Fatalf("the rule is not in the accepted contract: %q", accepted.Contract.Invariants)
		}
		suggested, err := s.SuggestedProjectInvariants(ctx, rt.ProjectID(), accepted.Contract.Invariants)
		if err != nil || len(suggested) != 0 {
			t.Fatalf("the accepted contract still carries a suggested rule: %v %v", suggested, err)
		}
		labeled := rt.labelSuggestedInvariants(ctx, accepted.Contract)
		if !hasRule(labeled.Invariants, rule) {
			t.Fatalf("the accepted rule is shown as suggested: %q", labeled.Invariants)
		}
		bound := false
		for _, ref := range accepted.Contract.Required {
			if ref.ID == rec.ID {
				bound = ref.Mandatory() && ref.Class == projectcontext.Constraint && ref.Revision == confirmed.Revision && ref.ContentDigest == confirmed.ContentDigest
			}
		}
		if !bound {
			t.Fatalf("the confirmed record does not bind in the accepted contract: %+v", accepted.Contract.Required)
		}
		// The saved accepted architecture says the same as the contract.
		var saved map[string]any
		if err := json.Unmarshal(acceptedState, &saved); err != nil {
			t.Fatal(err)
		}
		if rules := reviewRules(t, saved); !hasRule(rules, rule) || hasRule(rules, projectcontext.SuggestedPrefix+rule) {
			t.Fatalf("the accepted architecture still lists the rule as suggested: %q", rules)
		}
		if _, found, err := s.ReadPendingProjectContract(ctx, project, launch); err != nil || found {
			t.Fatalf("a revision still waits after the Accept: %v %v", found, err)
		}
	})
}
