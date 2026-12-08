//go:build !governed

package execution

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// Two independent tasks of a parallel plan edit the same file. One merges
// while the other is built from the old base; the second's merge is refused
// (stale base) and its rework is rebuilt on the integration head that holds
// the merged sibling (production v0.7.2 trial: every retry was refused with
// "durable task lane binding differs"). The advance admits exactly that
// newer base for the next attempt; any other base, a base that does not
// descend from the previous attempt's, or an advance while the attempt still
// runs, stays refused.
func TestExtremeReturnedLaneReworkAdvancesToIntegrationHead(t *testing.T) {
	e, parent, base := laneFixture(t)
	registerWritingHarness(e)
	ctx := t.Context()
	first, err := e.OpenTaskLane(ctx, parent.RunID, "task-1", base)
	if err != nil {
		t.Fatal(err)
	}
	newer := advanceHead(t, parent.Provenance.RepoRoot)

	// While the attempt has not finished, its base cannot move.
	running := mustRun(t, e, first.RunID)
	running.State = RunRunning
	if err = e.store.UpdateRun(ctx, running); err != nil {
		t.Fatal(err)
	}
	if err = e.AdvanceTaskLaneBase(ctx, parent.RunID, "task-1", newer); !errors.Is(err, ErrRunBlocked) {
		t.Fatalf("a running attempt's base advanced: %v", err)
	}
	finishLaneInStore(t, e, first.RunID)

	// Without the advance the rework keeps its original base.
	if _, err = e.OpenTaskLaneRework(ctx, parent.RunID, "task-1", newer, 1); !errors.Is(err, ErrRunConflict) || !strings.Contains(err.Error(), "durable task lane binding differs") {
		t.Fatalf("an unadvanced rework opened from another base: %v", err)
	}

	// A base that does not descend from the previous attempt's is refused.
	side := unrelatedCommit(t, parent.Provenance.RepoRoot, base)
	if err = e.AdvanceTaskLaneBase(ctx, parent.RunID, "task-1", side); !errors.Is(err, ErrRunConflict) {
		t.Fatalf("an unrelated base was admitted: %v", err)
	}

	if err = e.AdvanceTaskLaneBase(ctx, parent.RunID, "task-1", newer); err != nil {
		t.Fatal(err)
	}
	if err = e.AdvanceTaskLaneBase(ctx, parent.RunID, "task-1", newer); err != nil {
		t.Fatalf("repeating the advance: %v", err)
	}
	// The advance admits only the base it named.
	if _, err = e.OpenTaskLaneRework(ctx, parent.RunID, "task-1", advanceHead(t, parent.Provenance.RepoRoot), 1); !errors.Is(err, ErrRunConflict) {
		t.Fatalf("the advanced rework opened from an unnamed base: %v", err)
	}
	second, err := e.OpenTaskLaneRework(ctx, parent.RunID, "task-1", newer, 1)
	if err != nil {
		t.Fatalf("the rebuilt attempt was refused: %v", err)
	}
	latest := mustRun(t, e, parent.RunID)
	if second.BaseCommit != newer || second.Tasks["task-1"].BaseCommit != newer || second.ParentBinding != taskLaneBinding(latest, latest.Tasks["task-1"], newer) || latest.TaskLanes["task-1"] != second.RunID {
		t.Fatalf("rebuilt attempt binding: base %s", second.BaseCommit)
	}
	if kept := mustRun(t, e, first.RunID); kept.BaseCommit != base || kept.Tasks["task-1"].ResultCommit == "" {
		t.Fatal("the earlier attempt was not retained")
	}
	// Reopening it is idempotent, and its own rework keeps the newer base.
	if again, err := e.OpenTaskLaneRework(ctx, parent.RunID, "task-1", newer, 1); err != nil || again.RunID != second.RunID {
		t.Fatalf("reopening the rebuilt attempt: %v", err)
	}
	finishLaneInStore(t, e, second.RunID)
	if _, err = e.OpenTaskLaneRework(ctx, parent.RunID, "task-1", newer, 2); err != nil {
		t.Fatalf("a rework of the rebuilt attempt was refused: %v", err)
	}
}

// unrelatedCommit makes a root commit with base's tree: same files, but
// not a descendant of base.
func unrelatedCommit(t *testing.T, root, base string) string {
	t.Helper()
	tree, err := exec.Command("git", "-C", root, "rev-parse", base+"^{tree}").Output()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", root, "commit-tree", strings.TrimSpace(string(tree)), "-m", "unrelated").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
