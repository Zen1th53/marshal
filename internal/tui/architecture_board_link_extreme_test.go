//go:build !governed

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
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

	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	if _, err := w.ExecuteCommand(ctx, "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	if status, err := rt.ArchitectureReviewStatus(ctx); err != nil || !status.Accepted {
		t.Fatalf("terminal architecture status with an active goal: %+v %v", status, err)
	}
	goal, err := w.manualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-architecture-finished", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	var target string
	launchArchitectureBrowser = func(_ context.Context, link string) error {
		target = link
		return nil
	}
	for _, state := range []marshal.RunState{marshal.Dispatching, marshal.Closed} {
		runID := "RUN-architecture-" + string(state)
		seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{
			PlanID: p.ID, PlanVersion: p.Version, State: state, Settings: settings,
		})
		reply, err := w.cmd.Handle(ctx, "/marshal architecture")
		if err != nil || !strings.Contains(reply, "read only") || webLink.MatchString(reply) {
			t.Fatalf("terminal architecture while %s: %q, %v", state, reply, err)
		}
		link, readOnly, live = w.webArchitectureReview()
		assertArchitectureBoardTarget(t, target, link)
		if !live || !readOnly || manualReviewRequest(t, link, false, nil)["read_only"] != true {
			t.Fatalf("terminal command while %s did not serve the accepted map read only", state)
		}
	}
}

// While a revision waits for the owner's Accept, a (and /marshal
// architecture) opens that pending revision, the page the Web Board's link
// shows with Accept. It used to open the older accepted map, read only.
// acceptedArchitectureWorkspace is a workspace whose project has an
// accepted architecture (revision 1).
func acceptedArchitectureWorkspace(t *testing.T, session string) (*Workspace, context.Context) {
	t.Helper()
	w, rt := receiptTestWorkspace(t, session)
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
	if _, digest := rt.AcceptedArchitecture(ctx); digest == "" {
		t.Fatal("no accepted architecture")
	}
	return w, ctx
}

// With MARSHAL_WEB_OPEN=0 no browser opens, on any platform, and the reply
// says so and where the link is; it never says the view opened.
func TestArchitectureOpenKeptClosedNeverSaysOpened(t *testing.T) {
	w, ctx := acceptedArchitectureWorkspace(t, "kept-closed-architecture")
	origEnv := v2Getenv
	t.Cleanup(func() { v2Getenv = origEnv })
	v2Getenv = func(k string) string {
		if k == "MARSHAL_WEB_OPEN" {
			return "0"
		}
		return origEnv(k)
	}
	launch := launchArchitectureBrowser
	t.Cleanup(func() { launchArchitectureBrowser = launch })
	launchArchitectureBrowser = func(context.Context, string) error {
		t.Error("MARSHAL_WEB_OPEN=0 launched a browser")
		return nil
	}
	text, err := w.marshalArchitecture(ctx, "", "")
	if err != nil || strings.Contains(strings.ToLower(text), "opened") || !strings.Contains(text, "MARSHAL_WEB_OPEN=0") {
		t.Fatalf("kept-closed reply: %q, %v", text, err)
	}
}

func TestArchitectureKeyOpensPendingRevision(t *testing.T) {
	w, ctx := acceptedArchitectureWorkspace(t, "pending-architecture-key")
	pending := &gateContract{ID: "architecture", Revision: 2, Digest: "sha256:pending-revision-2"}
	w.gateContractSource = func(context.Context) (*gateContract, error) { return pending, nil }
	w.gates.contract = pending
	start := architectureContractReviewStart
	t.Cleanup(func() { architectureContractReviewStart = start })
	reviewed := make(chan string, 1)
	architectureContractReviewStart = func(_ *Workspace, _ context.Context, _ *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
		reviewed <- digest
		return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:9090/?token=" + strings.Repeat("a", 64), Done: make(chan struct{}), SourceContractDigest: digest}, nil
	}
	opened := make(chan string, 2)
	w.marshalSession().architectureBrowser = func(_ context.Context, link string) error { opened <- link; return nil }
	text, err := w.marshalArchitecture(ctx, "", "")
	if err != nil || strings.Contains(text, "accepted architecture") {
		t.Fatalf("a opened the accepted map while revision 2 waits: %q, %v", text, err)
	}
	select {
	case digest := <-reviewed:
		if digest != pending.Digest {
			t.Fatalf("review of %q, want the pending %q", digest, pending.Digest)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the pending revision's review was never prepared")
	}
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("the pending revision did not open")
	}
}
