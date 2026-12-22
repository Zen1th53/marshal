//go:build linux

package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

type testMockDriver struct{}

func (m *testMockDriver) Mode() marshal.WorkerMode {
	return marshal.Native
}

func (m *testMockDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	req.Brief = "task"
	req.Task.BaseCommit = "base"
	n := driver.Native{Binary: "/bin/sh", Args: func(driver.Request) []string { return []string{"-c", "echo test; sleep 30"} }, Parse: func([]byte) []marshal.CommandRecord { return nil }}
	return n.Launch(ctx, req)
}

func (m *testMockDriver) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	return marshal.HandIn{}, nil
}

func (m *testMockDriver) Cancel(h *driver.Handle) error {
	return (driver.Native{}).Cancel(h)
}

// readyForChatAtLaunch gives w what the Marshal chat's start at launch needs
// today: a project runtime with a checked strong model of provider (v0.9.13;
// "The planner also requires a strong model unless you choose a specific
// one"), the CLI attaches the runtime before it opens the Board;
// provider as the project's Marshal; and the work mode chosen, since a new
// project's chat waits for that choice (afterWorkModeChoice). w.workDir
// becomes the runtime's project root, so the chat and its records
// share one root. It returns that root.
func readyForChatAtLaunch(t *testing.T, w *Workspace, provider string) string {
	t.Helper()
	stubRoleModels(t, w, provider)
	chooseWorkModeForTest(t, w)
	root := w.providerRoot()
	w.workDir = root
	w.terminal = shownTerminal()
	if err := saveDefaultProvider(root, provider); err != nil {
		t.Fatal(err)
	}
	return root
}

// shownTerminal is a terminal the chat can be drawn on.
func shownTerminal() *Terminal {
	term := NewTerminal(strings.NewReader(""), &strings.Builder{})
	term.isTerm = true
	return term
}

// signedIn lets every provider pass its sign-in check.
func signedIn(t *testing.T) {
	t.Helper()
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
}

// stopWorkspaceWatchers ends the draft watcher before the test's folders go.
func stopWorkspaceWatchers(t *testing.T, w *Workspace) {
	t.Helper()
	t.Cleanup(func() {
		m := w.marshalSession()
		m.mu.Lock()
		cancel, done := m.draftCancel, m.draftDone
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
	})
}

// earlierSession is the session name versions before this one gave the project
// at root; their records carry it.
func earlierSession(root string) string {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	return statepath.Name + "-" + filepath.Base(root) + "-" + projectid.PathHash(root)
}
