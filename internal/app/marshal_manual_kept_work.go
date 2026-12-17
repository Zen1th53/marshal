package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// keptWorkMerging reports whether the kept worktree dir holds a merge of the
// run's work that stopped on a conflict (left for the worker to resolve).
func keptWorkMerging(ctx context.Context, dir string) bool {
	return worktree.PendingMergeHead(ctx, dir) != ""
}

// carryManualKeptWork prepares a default-edition Manual task whose earlier
// build ran out of time with unfinished work kept in its worktree, before
// admission checks its base:
//   - the folder is gone (the owner removed it): the task starts again from
//     the run's current work on a new branch;
//   - the recorded worktree is there but unusable: the build stops;
//   - the run's work moved on since (another task merged): Marshal commits
//     the unfinished work on the task branch and merges the run's current
//     work into it, so the build continues on the new base; a conflict is
//     left in the worktree for the worker, whose brief says so;
//   - the work cannot be carried (the base was rewritten, the merge failed
//     for another reason): the unfinished work is saved under a recovery
//     ref and the build stops so the owner can decide how to proceed.
//
// The owner never has to move or remove folders by hand.
func (s *MarshalService) carryManualKeptWork(ctx context.Context, runID string, run marshal.Run, rev int64, i int) (marshal.Run, int64, error) {
	t := run.Tasks[i]
	if !standaloneManualRun(run) || t.KeptWork == "" || t.ResultCommit != "" || t.FailedAttemptCommit != "" {
		return run, rev, nil
	}
	dir := s.unfinishedTaskWork(ctx, runID, t)
	if dir == "" {
		if _, err := os.Stat(t.KeptWork); errors.Is(err, fs.ErrNotExist) {
			// The folder is gone: nothing is left to carry, so the task
			// starts again from the run's current work on a new branch.
			run.Tasks[i].KeptWork = ""
			run.Tasks[i].Branch = marshalTaskBranch(runID, t.PlanTaskID, rev+1)
			if err := s.save(ctx, runID, run, rev); err != nil {
				return run, rev, err
			}
			return run, rev + 1, nil
		}
		return run, rev, fmt.Errorf("task %s: its recorded unfinished work is unavailable at %s", t.PlanTaskID, t.KeptWork)
	}
	head, has, err := s.observeIntegrationHead(ctx, runID, run)
	if err != nil || !has || head == "" || head == t.BaseCommit {
		// Nothing moved under the kept work: the build continues on its base.
		return run, rev, err
	}
	saveAside := func(cause string) (marshal.Run, int64, error) {
		_, _ = gitMarshal(ctx, dir, "merge", "--abort")
		if err := commitKeptWork(ctx, dir, t.PlanTaskID, keptDeclaredFiles(t)); err != nil {
			return run, rev, fmt.Errorf("task %s: its unfinished work could not be saved before starting again (%s): %w", t.PlanTaskID, cause, err)
		}
		tip, err := gitMarshal(ctx, dir, "rev-parse", "HEAD")
		if err != nil {
			return run, rev, err
		}
		if _, err := gitMarshal(ctx, s.Repository, "update-ref", worktree.RecoveryRefPrefix+t.Branch+"/"+tip, tip); err != nil {
			return run, rev, err
		}
		return run, rev, fmt.Errorf("task %s: %s; its unfinished work is preserved at %s", t.PlanTaskID, cause, dir)
	}
	if keptWorkMerging(ctx, dir) {
		return run, rev, fmt.Errorf("task %s: the integration head moved again while conflicts were unresolved in %s", t.PlanTaskID, dir)
	}
	if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", t.BaseCommit, head); err != nil {
		return saveAside("the run's work was rewritten")
	}
	if err := commitKeptWork(ctx, dir, t.PlanTaskID, keptDeclaredFiles(t)); err != nil {
		return run, rev, fmt.Errorf("task %s: its unfinished work could not be committed to carry it onto the merged work: %w", t.PlanTaskID, err)
	}
	if _, err := gitMarshal(ctx, dir, "merge", "--no-edit", "-m", "Marshal: bring the merged work into "+t.PlanTaskID, head); err != nil && !keptWorkMerging(ctx, dir) {
		return saveAside("merging the run's work failed")
	}
	run.Tasks[i].BaseCommit = head
	if err := s.save(ctx, runID, run, rev); err != nil {
		return run, rev, err
	}
	return run, rev + 1, nil
}

// keptDeclaredFiles are the files the task claims; an open-scope task claims
// none (its Files is only a record of top-level names).
func keptDeclaredFiles(t marshal.Task) []string {
	if t.OpenScope {
		return nil
	}
	return t.Files
}

// commitKeptWork commits whatever unfinished work dir holds on its branch.
//
// Compiled executables a build left untracked outside the task's own files
// are deleted, not committed.
func commitKeptWork(ctx context.Context, dir, taskID string, declared []string) error {
	if unmerged, err := worktree.UnmergedPaths(ctx, dir); err != nil {
		return err
	} else if unmerged {
		return fmt.Errorf("task %s: unresolved paths are preserved in %s", taskID, dir)
	}
	if untracked, err := gitMarshalStdout(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		var paths []string
		for _, p := range strings.Split(untracked, "\x00") {
			if p != "" {
				paths = append(paths, p)
			}
		}
		worktree.RemoveBuildOutputs(dir, worktree.BuildOutputs(dir, paths, declared))
	}
	status, err := gitMarshalStdout(ctx, dir, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil || strings.TrimSpace(status) == "" {
		return err
	}
	if _, err := gitMarshal(ctx, dir, "add", "-A"); err != nil {
		return err
	}
	_, err = gitMarshal(ctx, dir, "commit", "--no-verify", "-m", taskID+": unfinished work kept by Marshal")
	return err
}

// manualKeptConflictBrief follows manualKeptWorkBrief when carrying the kept
// work onto the run's merged work stopped on a conflict.
const manualKeptConflictBrief = "Marshal saved the unfinished work and started merging the run's current work into it. Keep both changes' intent when resolving conflicts.\n\n"
