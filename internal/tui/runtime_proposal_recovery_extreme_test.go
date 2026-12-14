//go:build !governed

package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// A revision the runtime drafted itself belongs to no Marshal chat. The
// terminal's proposal recovery pass used to expire it as the submission of a
// launch that is not live ("launch revoked"), a moment after it appeared: the
// owner's review page then refused Accept and the Auto run stopped at
// delivery. Recovery must leave it pending.
func TestProposalRecoveryKeepsRuntimeDraftedRevision(t *testing.T) {
	ctx := t.Context()
	repo := testgit.New(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	root := rt.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "main.go"}, {"commit", "-m", "Add source for architecture"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if draft, err := rt.RegisterProjectStructureDraft(ctx); err != nil || !draft.Registered {
		t.Fatalf("register architecture: %+v, %v", draft, err)
	}
	binding := rt.ProjectContractBinding()
	pending, found, err := rt.Store().ReadPendingProjectContract(ctx, binding, "")
	if err != nil || !found || pending.Launch != app.StructureLaunch {
		t.Fatalf("pending draft = %+v, found %t, %v", pending, found, err)
	}
	w := &Workspace{store: rt.Store(), projectID: binding.StorageID}
	if !w.staleProposalMCP(pending.Occurrence) {
		t.Fatal("recovery would replay a runtime-drafted revision as a chat proposal")
	}
	w.recoverMarshalProposals()
	stored, err := rt.Store().MCPProposal(ctx, binding.StorageID, pending.Occurrence)
	if err != nil || stored.State != "admitted" {
		t.Fatalf("runtime draft after recovery: %q, %v", stored.State, err)
	}
	if again, found, err := rt.Store().ReadPendingProjectContract(ctx, binding, ""); err != nil || !found || again.Digest != pending.Digest {
		t.Fatalf("draft no longer pending after recovery: found %t, %v", found, err)
	}
}

// While the Board asks for the architecture Accept, /marshal web copy copies
// the Board link that opens Architecture.
func TestMarshalWebCopyOpensArchitectureWhileAcceptPending(t *testing.T) {
	webBoardSeams(t)
	orig := webLinkCopy
	t.Cleanup(func() { webLinkCopy = orig })
	var copied string
	webLinkCopy = func(_ *Workspace, text string) (bool, error) { copied = text; return true, nil }
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.gates.mu.Lock()
	w.gates.contract = &gateContract{ID: "calc-project", Revision: 2, Digest: "sha256:draft"}
	w.gates.mu.Unlock()
	// The Accept is pending only while that revision's review is up (P70).
	openReviewForTest(t, w, "sha256:draft")
	if _, err := w.cmd.Handle(t.Context(), "/marshal web copy"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(copied, "#architecture") || webLink.FindString(copied) == "" {
		t.Fatalf("copied %q, want the Board link to Architecture", copied)
	}
	w.gates.mu.Lock()
	w.gates.contract = nil
	w.gates.mu.Unlock()
	if _, err := w.cmd.Handle(t.Context(), "/marshal web copy"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(copied, "#architecture") {
		t.Fatalf("copied %q with no Accept pending", copied)
	}
}

// The card that asks for the Accept carries the Board link to Architecture
// even when no Board was running when it was first painted.
func TestArchitectureAcceptCardLinkWithoutRunningBoard(t *testing.T) {
	webBoardSeams(t)
	w := emptyBoardWorkspace(t)
	defer w.Close()
	g := ownerGate{key: "architecture:calc:2:sha256:draft", contractDigest: "sha256:draft", kind: decisionArchitecture, autoReview: true}
	deadline := time.Now().Add(5 * time.Second)
	for {
		link := w.architectureCardLink(g)
		if link != "" {
			if !strings.HasSuffix(link, "#architecture") {
				t.Fatalf("card link %q does not open Architecture", link)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the Accept card never showed a Board link")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
