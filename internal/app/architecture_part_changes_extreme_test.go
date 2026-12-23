//go:build !governed

package app

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// acceptNextContract accepts the revision after c, with this change.
func acceptNextContract(t *testing.T, r *Runtime, c projectcontext.Contract, change func(*projectcontext.Contract)) projectcontext.Contract {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	base, err := c.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	c.Revision++
	c.SupersedesDigest, c.RevisionReason = base, "The next step"
	c.Components, c.Connections = append([]projectcontext.Component(nil), c.Components...), append([]projectcontext.Connection(nil), c.Connections...)
	change(&c)
	id := fmt.Sprintf("part-change-%d", c.Revision)
	proposal := store.MCPProposal{ID: "mcp:" + id, Launch: "resolver-launch", Owner: "owner", Provider: "codex", Submission: id}
	source, _, err := r.store.AdmitMCPProjectContract(ctx, proposal, store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: c.Revision - 1, Contract: c})
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := c.CanonicalDigest()
	binding, _ := json.Marshal(store.ProjectContractApprovalBinding{ProposalDigest: source.Digest, ContractDigest: digest, InventoryDigest: c.ReviewedInventoryDigest, ExpectedVersion: c.Revision - 1})
	req := permission.Request{Kind: "project-contract", Object: c.ID, Scope: r.ProjectID(), Who: "Marshal", Reason: "Review the next step", ProposalID: source.ID, ApprovalBinding: string(binding), SourceLaunch: source.Launch, SourceOccurrence: "mcp:decide-" + id}
	raw, _ := json.Marshal(map[string]any{"action": "decide", "id": "QUESTION-" + id, "allow": true, "reason": "Reviewed"})
	if _, _, err = r.store.AdmitMCPProposal(ctx, r.ProjectID(), store.MCPProposal{ID: req.SourceOccurrence, Launch: source.Launch, Owner: source.Owner, Provider: source.Provider, Submission: "decide-" + id, Payload: string(raw)}); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(req)
	if err = r.store.AcceptMCPDecision(ctx, r.ProjectID(), req.SourceOccurrence, string(request), req.Key()); err != nil {
		t.Fatal(err)
	}
	if err = r.store.SetMCPProposalState(ctx, r.ProjectID(), req.SourceOccurrence, "applying", "protected fixture effect"); err != nil {
		t.Fatal(err)
	}
	c, err = r.store.CommitMCPProjectContractDecision(ctx, req, true, store.ProjectContextAudience{Actor: "owner", ScopeIDs: []string{r.ProjectID()}}, now,
		model.Event{ID: "accepted-" + id, ProjectID: r.ProjectID(), Type: "PERMISSION_DECIDED", Timestamp: now, Data: map[string]any{"kind": req.Kind, "object": req.Object, "scope": req.Scope, "allow": true, "source": "marshal", "source_occurrence": req.SourceOccurrence}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Each part names the revision that changed it last: the first one for a part
// that never changed, and for a new or changed connection the part it starts
// from. Without a goal on record none is named.
func TestPartsNameTheRevisionThatChangedThem(t *testing.T) {
	r := architectureServerRuntime(t)
	first, _ := requiredAcceptedContextFixture(t, r)
	changes := func(ids ...string) map[string]int64 {
		snapshot := architectureworkspace.Snapshot{Parts: map[string]architectureworkspace.PartDetail{}}
		for _, id := range ids {
			snapshot.Parts[id] = architectureworkspace.PartDetail{}
		}
		r.namePartChanges(t.Context(), &snapshot)
		out := map[string]int64{}
		for id, part := range snapshot.Parts {
			if part.Change != nil {
				out[id] = part.Change.Revision
				if part.Change.Goal != "" {
					t.Errorf("%s names a goal nobody recorded: %q", id, part.Change.Goal)
				}
			}
		}
		return out
	}
	want := func(when string, got, want map[string]int64) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	want("the first map", changes("core", "unknown"), map[string]int64{"core": 1})
	second := acceptNextContract(t, r, first, func(c *projectcontext.Contract) {
		c.Components = append(c.Components, projectcontext.Component{ID: "store", Responsibility: "Keep the records", Paths: []string{"store"}},
			projectcontext.Component{ID: "web", Responsibility: "Show the records", Paths: []string{"web"}, Dependencies: []string{"store"}})
		c.Connections = append(c.Connections, projectcontext.Connection{From: "web", To: "store", Carries: "records"})
	})
	want("two new parts", changes("core", "store", "web"), map[string]int64{"core": 1, "store": 2, "web": 2})
	third := acceptNextContract(t, r, second, func(c *projectcontext.Contract) {
		c.Components[0].Dependencies = []string{"store"}
		c.Connections = append(c.Connections, projectcontext.Connection{From: "core", To: "store", Carries: "orders"})
	})
	want("a new connection", changes("core", "store", "web"), map[string]int64{"core": 3, "store": 2, "web": 2})
	acceptNextContract(t, r, third, func(c *projectcontext.Contract) {
		c.Components[1].Responsibility = "Keep and count the records"
	})
	want("a changed part", changes("core", "store", "web"), map[string]int64{"core": 3, "store": 4, "web": 2})
}
