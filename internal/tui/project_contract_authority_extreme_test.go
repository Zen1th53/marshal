//go:build linux && !governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// Trials: the project contract was typed into the Marshal chat as a raw
// "Decision request" owner turn, re-sent with a new id on every re-delivery
// (6-7 copies), and the Marshal, unable to accept it, declined it, which
// was recorded as "declined" though the owner declined nothing. Accepting
// the architecture is the owner's alone: the request waits for the owner's
// Accept and never reaches the Marshal as a decision.
func TestProjectContractWaitsForTheOwnerNotTheMarshal(t *testing.T) {
	w, lease, _ := liveMCPFixture(t)
	bin := filepath.Join(t.TempDir(), "tmux")
	log := filepath.Join(t.TempDir(), "tmux.log")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(bin)
	t.Cleanup(tmux.ResetBinaryPath)
	id := occurrenceMCP(lease.id, "project-purpose-draft")
	_, _, err := w.store.AdmitMCPProposal(t.Context(), w.projectID, store.MCPProposal{ID: id, Launch: lease.id, Owner: lease.owner, Provider: lease.provider, Submission: "project-purpose-draft", Payload: `{"action":"project-contract"}`})
	if err != nil {
		t.Fatal(err)
	}
	req := permission.Request{Kind: "project-contract", Object: "ARCH-project", Scope: w.projectID, Who: "Marshal", Reason: "Review project purpose and architecture", ProposalID: id, SourceOccurrence: id, SourceLaunch: lease.id}
	// Routed again and again (recovery passes, re-deliveries, a relaunch).
	for range 7 {
		if !w.routeBuildPermission(t.Context(), req) {
			t.Fatal("contract draft was not routed")
		}
	}
	w.permissions.mu.Lock()
	pending := len(w.permissions.build.pending)
	_, held := w.permissions.build.ownerHeld[req.Key()]
	outstanding := w.permissions.outstanding[req.Key()]
	w.permissions.mu.Unlock()
	if pending != 0 {
		t.Fatalf("the contract was put to the Marshal as a decision: pending=%d", pending)
	}
	if !held || !outstanding {
		t.Fatalf("the contract does not wait for the owner: held=%v outstanding=%v", held, outstanding)
	}
	if raw, _ := os.ReadFile(log); strings.Contains(string(raw), "Decision request") {
		t.Fatalf("a decision request was typed into the chat: %s", raw)
	}
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if (e.Type == "PERMISSION_REQUESTED" || e.Type == "PERMISSION_DECIDED" || e.Type == "PERMISSION_REDELIVERY_SCHEDULED") && e.Data["kind"] == "project-contract" {
			t.Fatalf("a Marshal decision was recorded for the contract: %s %+v", e.Type, e.Data)
		}
	}
	p, err := w.store.MCPProposal(t.Context(), w.projectID, id)
	if err != nil || p.State != "admitted" {
		t.Fatalf("the draft was settled without the owner: state=%q error=%v", p.State, err)
	}
	if raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal")); strings.Contains(string(raw), "declined") {
		t.Fatalf("a decline was recorded: %s", raw)
	}
}
