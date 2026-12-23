//go:build !governed

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// Dropping a task leaves the folder of an earlier build in which the owner has
// a conversation open, and names it. The other old folder goes.
func TestDropKeepsAnOldFolderWithAnOpenConversation(t *testing.T) {
	hostTestHome(t)
	m, first, _ := manualParallelFixture(t)
	host, err := NewExecutionHost(m.r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(m.ctx) })
	sessions, err := newHostSessions(m.ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = errors.Join(sessions.stop(), sessions.close()) })
	base := marshalGit(t, m.r.ProjectRoot(), "rev-parse", "HEAD")
	add := func(revision int64) string {
		branch := marshalTaskBranch(m.runID, first, revision)
		made, err := worktree.New(m.service.Repository, m.service.Worktrees).Prepare(m.ctx, model.WorktreeRequest{
			TaskID: taskArtifactID(m.runID, marshal.Task{PlanTaskID: first, Branch: branch}), Branch: branch, BaseCommit: base})
		if err != nil {
			t.Fatal(err)
		}
		return made.Path
	}
	unused, open := add(901), add(902)
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	if _, err := sessions.Open(m.ctx, HostSessionStart{ID: "own", Provider: "claude", Driver: driver.factory(), Again: true,
		Work: taskFolder{Folders: []string{open}}}); err != nil {
		t.Fatal(err)
	}
	reply, err := m.stage("drop", first)
	if err != nil || !strings.Contains(reply, "is dropped") || !strings.Contains(reply, filepath.Base(open)) || strings.Contains(reply, filepath.Base(unused)) {
		t.Fatalf("drop = %q, %v", reply, err)
	}
	if _, err := os.Stat(open); err != nil {
		t.Fatalf("the folder went away under the conversation: %v", err)
	}
	if _, err := os.Stat(unused); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the unused folder is still there: %v", err)
	}
}
