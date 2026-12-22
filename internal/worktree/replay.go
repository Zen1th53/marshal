package worktree

import (
	"context"
	"errors"
	"fmt"
)

// Replay describes the net change of a recorded attempt, independently of
// how many commits the worker made. Onto is the new worktree's admitted base.
type Replay struct {
	Base, Result, Onto string
	// Owner says that the owner did this work, in a task that was taken over.
	Owner bool `json:",omitempty"`
}

const ReplayBrief = "Marshal carried the prior work into this build. Inspect the changes with git status and git diff HEAD before continuing the task.\n\n"

const ownerReplayBrief = "The owner of this project worked on this task and has given it back. The files are in this worktree as the owner left them, with what an earlier worker had not finished. Inspect them with git status and git diff HEAD first. Continue from them and keep the owner's changes. A hand-in may only touch the files of this task: take any other changed file out of it, and name that file in your answer.\n\n"

// Brief tells the next worker what is already in its worktree.
func (r Replay) Brief() string {
	if r.Owner {
		return ownerReplayBrief
	}
	return ReplayBrief
}

// ApplyReplay stages the hand-in's net change on the new base. Git leaves
// genuine conflicts in the index and working files for the worker to resolve.
func (m *Manager) ApplyReplay(ctx context.Context, path string, replay Replay) error {
	head, err := m.git(ctx, path, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != replay.Onto {
		return errors.New("rebuild worktree moved before replay")
	}
	tree, err := m.git(ctx, path, "rev-parse", "--verify", replay.Result+"^{tree}")
	if err != nil {
		return err
	}
	// A synthetic commit gives Git the exact original attempt base even if
	// the hand-in itself is a merge or contains several worker commits.
	change, err := m.git(ctx, path, "commit-tree", tree, "-p", replay.Base, "-m", "Marshal: replay prior work")
	if err != nil {
		return err
	}
	if _, err := m.git(ctx, path, "cherry-pick", "--no-commit", "--strategy=ort", change); err != nil {
		conflicts, inspectErr := UnmergedPaths(ctx, path)
		if inspectErr != nil || !conflicts || ctx.Err() != nil {
			return errors.Join(fmt.Errorf("replay prior work: %w", err), inspectErr, ctx.Err())
		}
	}
	return nil
}

type replayKey struct{}

type taskReplay struct {
	taskID string
	replay *Replay
}

// WithTaskReplay passes a seed to the governed worktree owner for one task.
func WithTaskReplay(ctx context.Context, taskID string, replay *Replay) context.Context {
	return context.WithValue(ctx, replayKey{}, taskReplay{taskID, replay})
}

func TaskReplay(ctx context.Context, taskID string) *Replay {
	binding, _ := ctx.Value(replayKey{}).(taskReplay)
	if binding.taskID != taskID {
		return nil
	}
	return binding.replay
}

// UnmergedPaths reports whether Git still needs a resolution staged.
func UnmergedPaths(ctx context.Context, path string) (bool, error) {
	out, err := new(Manager).git(ctx, path, "ls-files", "--unmerged")
	return out != "", err
}

// PendingMergeHead returns the pending merge parent when there is one.
func PendingMergeHead(ctx context.Context, path string) string {
	head, err := new(Manager).git(ctx, path, "rev-parse", "-q", "--verify", "MERGE_HEAD")
	if err != nil {
		return ""
	}
	return head
}

// VerifyReplay checks the staged result on re-entry after provider approval.
// An unrelated dirty checkout must never be treated as a replay.
func (m *Manager) VerifyReplay(ctx context.Context, path string, replay Replay) error {
	tree, err := m.git(ctx, path, "merge-tree", "--write-tree", "--merge-base="+replay.Base, replay.Onto, replay.Result)
	if err != nil {
		return err
	}
	index, err := m.git(ctx, path, "write-tree")
	if err != nil {
		return err
	}
	if index != tree {
		return errors.New("staged changes differ from the approved replay")
	}
	if _, err = m.git(ctx, path, "diff", "--quiet", "--"); err != nil {
		return err
	}
	other, err := m.git(ctx, path, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	if other != "" {
		return errors.New("untracked files in the replay worktree")
	}
	return nil
}
