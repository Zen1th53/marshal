package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// lazyStartWorkspace is a headless Board over a runtime opened the way the
// Board opens it, with the project knowledge index deferred.
func lazyStartWorkspace(t *testing.T) (*Workspace, *app.Runtime) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MARSHAL_REDUCED_MOTION", "")
	t.Setenv("TERM", "xterm-256color")
	repo := testgit.New(t)
	for _, name := range []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo.Path(), name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.BootstrapWithOptions(t.Context(), repo.Path(), app.BootstrapOptions{DeferKnowledgeIndex: true}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	rt, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	w := NewWorkspace(nil, "demo", "session")
	w.homeBoard = true
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.runtime = rt
	w.workDir = rt.ProjectRoot()
	return w, rt
}

// TestWorkspaceStartDoesNotBuildKnowledgeIndex guards the lazy start: the
// Board's start step only listens for an index build, so the start neither
// builds the index nor shows "Indexing this project", and the launch scan
// records the knowledge as not read yet instead of starting the index.
func TestWorkspaceStartDoesNotBuildKnowledgeIndex(t *testing.T) {
	w, rt := lazyStartWorkspace(t)
	before := app.KnowledgeIndexBuilds()

	// The step Workspace.Run takes at start for the project index.
	w.watchProjectKnowledgeIndex()

	if got := app.KnowledgeIndexBuilds(); got != before {
		t.Fatalf("the Board start built the project knowledge index %d time(s); want none", got-before)
	}
	if st := rt.KnowledgeIndexStatus(); st.Indexing || st.Done || !st.Pending {
		t.Fatalf("index status after start = %+v, want pending and not running", st)
	}
	if line := w.knowledgeIndexLine(true); line != "" {
		t.Fatalf("Board start shows index progress %q; want none", line)
	}
	w.launch.mu.Lock()
	w.launch.phase = launchReady
	w.launch.mu.Unlock()
	lines, _, _ := w.frameLinesVitals(120, 30, false)
	if frame := StripANSI(strings.Join(lines, "\n")); strings.Contains(frame, "Indexing this project") {
		t.Fatalf("Board start shows %q:\n%s", "Indexing this project", frame)
	}

	// The launch scan's knowledge part neither starts the index nor fetches.
	fetches := 0
	origFetch := projectKnowledgeFetch
	projectKnowledgeFetch = func(context.Context, *app.Runtime, string) (string, error) {
		fetches++
		return "", nil
	}
	t.Cleanup(func() { projectKnowledgeFetch = origFetch })
	origParts := launchScanParts
	t.Cleanup(func() { launchScanParts = origParts })
	launchScanParts.git = func(context.Context, string) (scanGit, error) { return scanGit{Branch: "main"}, nil }
	launchScanParts.files = func(context.Context, string) (scanFiles, error) { return scanFiles{}, nil }
	launchScanParts.worktrees = func(context.Context, string) (int, error) { return 0, nil }
	launchScanParts.unmerged = func(context.Context, string) ([]string, error) { return nil, nil }
	launchScanParts.run = func(context.Context, *Workspace, string) (*scanRun, error) { return nil, nil }
	launchScanParts.runs = func(context.Context, string) (int, error) { return 0, nil }
	launchScanParts.limits = func(context.Context, *Workspace) ([]scanLimit, error) { return nil, nil }
	launchScanParts.knowledge = defaultScanKnowledge

	scan := w.runLaunchScan(t.Context(), rt.ProjectRoot())
	if !errors.Is(scan.KnowledgeErr, errKnowledgeNotReadYet) {
		t.Fatalf("launch scan knowledge error = %v, want errKnowledgeNotReadYet", scan.KnowledgeErr)
	}
	if fetches != 0 {
		t.Fatalf("launch scan read project knowledge %d time(s); want none", fetches)
	}
	if got := app.KnowledgeIndexBuilds(); got != before {
		t.Fatalf("launch scan built the project knowledge index %d time(s); want none", got-before)
	}
	if st := rt.KnowledgeIndexStatus(); st.Indexing || st.Done {
		t.Fatalf("index status after launch scan = %+v, want not started", st)
	}
}
