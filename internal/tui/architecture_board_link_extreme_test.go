//go:build !governed

package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebAcceptedArchitectureShowsReadOnlyWithoutBrowser(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "accepted-architecture")
	ctx, root := t.Context(), rt.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitOutputInDir(t, root, "add", "main.go")
	gitOutputInDir(t, root, "commit", "-m", "Add source for the architecture")
	if draft, err := rt.RegisterProjectStructureDraft(ctx); err != nil || !draft.Registered {
		t.Fatalf("register structure: %+v, %v", draft, err)
	}
	if _, _, err := rt.RecordProjectContractOperatorInstruction(ctx, w.sessionID, app.StructureLaunch, "browser:accepted-map", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := rt.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
		t.Fatalf("apply owner acceptance: %v, %v", applied, err)
	}
	open := launchArchitectureBrowser
	t.Cleanup(func() { launchArchitectureBrowser = open })
	launchArchitectureBrowser = func(context.Context, string) error {
		t.Error("the accepted architecture action launched a browser")
		return nil
	}
	c := mustTeamCapability(t, w, "team/architecture.open", "architecture")
	a := runTestAction(t, w, c, "80112233445566778899aabbccddeeff", webboard.SettingPayload{})
	if res := w.webTeamCommand(a); res.Status != "done" || res.Text != "The accepted architecture is shown below, read only." {
		t.Fatalf("accepted architecture action: %+v", res)
	} else {
		assertNoArchitectureResultLink(t, res)
	}
	link, readOnly, live := w.webArchitectureReview()
	if link == "" || !readOnly || !live {
		t.Fatalf("accepted architecture review: link present=%v, read-only=%v, live=%v", link != "", readOnly, live)
	}
	if state := manualReviewRequest(t, link, false, nil); state["read_only"] != true {
		t.Fatalf("the accepted review serves writable state: %+v", state)
	}
	if err := w.webTeam.review.Close(); err != nil {
		t.Fatal(err)
	}
	if link, _, live = w.webArchitectureReview(); live || link != "" {
		t.Fatal("the Board kept the accepted map after its review closed")
	}
}
