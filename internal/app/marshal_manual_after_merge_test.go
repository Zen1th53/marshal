//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// A merge that ends before anything moved, by a failure or by a crash, gives
// the hand-in back: the acceptance was only the merge order's own.
func TestManualMergeThatEndedEarlyGivesTheHandInBack(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(map[bool]string{false: "failure", true: "crash"}[crash], func(t *testing.T) {
			m, first, _ := manualParallelFixture(t)
			if reply, err := m.stage("build", first); err != nil {
				t.Fatalf("build = %q, %v", reply, err)
			}
			run, err := m.service.Snapshot(m.ctx, m.runID)
			if err != nil {
				t.Fatal(err)
			}
			// Git cannot make the run's branch: the merge breaks after its journal.
			lock := filepath.Join(m.r.ProjectRoot(), ".git", "refs", "heads", integrationBranch(m.runID, run)+".lock")
			if crash {
				var saved marshal.Run
				m.service.lifecycleBoundary = func(kind, boundary string) error {
					if kind != "merge" || boundary != "intent" {
						return nil
					}
					saved, _ = m.service.Snapshot(m.ctx, m.runID)
					return errors.New("the process is gone")
				}
				_, _ = m.stage("merge", first)
				m.service.lifecycleBoundary = nil
				if i := taskIndex(saved, first); i < 0 || saved.Operation == nil || saved.Tasks[i].State != marshal.Accepted {
					t.Fatalf("the merge was not cut off after its journal: %+v", saved.Operation)
				}
				row, err := m.r.Store().GetMarshalRun(m.ctx, m.r.ProjectID(), m.runID)
				if err != nil {
					t.Fatal(err)
				}
				if err := m.service.save(m.ctx, m.runID, saved, row.Revision); err != nil {
					t.Fatal(err)
				}
				if err := m.service.RecoverPendingOperations(m.ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(lock, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				journaled := false
				m.service.lifecycleBoundary = func(kind, boundary string) error {
					journaled = journaled || kind == "merge" && boundary == "intent"
					return nil
				}
				if reply, err := m.stage("merge", first); err == nil {
					t.Fatalf("the merge did not fail: %q", reply)
				}
				m.service.lifecycleBoundary = nil
				if !journaled {
					t.Fatal("the merge failed before its journal")
				}
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
			}
			if task := m.task(first); task.State != marshal.HandedIn || task.ResultCommit == "" {
				run, _ := m.service.Snapshot(m.ctx, m.runID)
				t.Fatalf("after the merge that ended early the task is %s; run %s, pause %+v, operation kept %v", task.State, run.State, run.Pause, run.Operation != nil)
			}
			if reply, err := m.stage("merge", first); err != nil || !strings.Contains(reply, "is merged") {
				t.Fatalf("merge again = %q, %v", reply, err)
			}
		})
	}
}

// A drop removes the empty folder an earlier, stopped build of the task left
// and keeps one that holds work.
func TestManualDropRemovesFoldersOfEarlierBuilds(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	base := marshalGit(t, m.r.ProjectRoot(), "rev-parse", "HEAD")
	add := func(revision int64, task string) string {
		branch := marshalTaskBranch(m.runID, task, revision)
		made, err := worktree.New(m.service.Repository, m.service.Worktrees).Prepare(m.ctx, model.WorktreeRequest{
			TaskID: taskArtifactID(m.runID, marshal.Task{PlanTaskID: task, Branch: branch}), Branch: branch, BaseCommit: base})
		if err != nil {
			t.Fatal(err)
		}
		return made.Path
	}
	empty, worked, other := add(901, first), add(902, first), add(901, second)
	if err := os.WriteFile(filepath.Join(worked, "half.txt"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply, err := m.stage("drop", first)
	if err != nil || !strings.Contains(reply, "is dropped") || !strings.Contains(reply, filepath.Base(worked)) || strings.Contains(reply, filepath.Base(empty)) {
		t.Fatalf("drop = %q, %v", reply, err)
	}
	if _, err := os.Stat(empty); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the empty folder is still there: %v", err)
	}
	for _, path := range []string{worked, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}

// The owner's own return ends the merge offer; his merge order still works.
func TestManualOwnerReturnEndsTheMergeOffer(t *testing.T) {
	m, first, _ := manualParallelFixture(t)
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("build = %q, %v", reply, err)
	}
	owner := *m.service
	owner.ApprovalActor = func(context.Context, string, string) (string, error) { return "local-uid:1", nil }
	if _, err := owner.ReturnByUser(m.ctx, m.runID, first, "say it louder"); err != nil {
		t.Fatal(err)
	}
	option, err := ReadManualCheckedMerge(m.ctx, m.r.Store(), m.runID, m.task(first))
	if err != nil {
		t.Fatal(err)
	}
	if option.Attempt == 0 || option.Offered() || option.Warning != "You sent "+first+" back: say it louder." {
		t.Fatalf("merge option after the owner's return = %+v", option)
	}
	if reply, err := m.stage("merge", first); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("the owner's merge order = %q, %v", reply, err)
	}
}

// A delivery stopped by a change on the owner's branch is told in plain words
// at once and to a surface that reads the run later.
func TestManualDeliveryStopIsKeptForTheCard(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	if reply, err := m.stage("drop", second); err != nil {
		t.Fatalf("drop = %q, %v", reply, err)
	}
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("build = %q, %v", reply, err)
	}
	root := m.r.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "order-1.txt"), []byte("the owner's own"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", "order-1.txt")
	marshalGit(t, root, "commit", "-qm", "My own file")
	stopped := func() string {
		run, err := m.service.Snapshot(m.ctx, m.runID)
		if err != nil {
			t.Fatal(err)
		}
		attempts, err := m.r.Store().ManualAttempts(m.ctx, m.r.ProjectID(), m.runID)
		if err != nil {
			t.Fatal(err)
		}
		return ManualDeliveryStop(run, attempts)
	}
	if reply, err := m.stage("merge", first); err != nil || !strings.Contains(reply, "changed the same files") {
		t.Fatalf("merge = %q, %v", reply, err)
	}
	if got := stopped(); !strings.Contains(got, "changed the same files") || !strings.Contains(got, "close the run again") {
		t.Fatalf("after the merge the card has %q", got)
	}
	_, err := m.stage("close", "")
	if got := DeliveryStopSentence(err); got == "" || got != stopped() || strings.Contains(got, "merge-tree") {
		t.Fatalf("close = %v; sentence %q, card %q", err, got, stopped())
	}
}
