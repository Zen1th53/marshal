package app

import (
	"cmp"
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// UndeliveredWork is where the work of a run closed without delivery is, from
// its record alone. A run closed by an older version has no such record: its
// integration branch exists only when one of its tasks merged.
func UndeliveredWork(runID string, run marshal.Run) marshal.UndeliveredWork {
	if run.Undelivered != nil {
		return *run.Undelivered
	}
	var work marshal.UndeliveredWork
	for _, t := range run.Tasks {
		switch {
		case t.State == marshal.Merged:
			work.Integration = integrationBranch(runID, run)
		case t.ResultCommit != "" && t.Branch != "" && t.State != marshal.Cancelled:
			work.Branches = append(work.Branches, t.Branch)
		}
	}
	return work
}

// findUndeliveredWork looks up, as the owner closes the run, which branches
// and worktrees really hold its work. What git cannot confirm is not named.
func (s *MarshalService) findUndeliveredWork(ctx context.Context, runID string, run marshal.Run) marshal.UndeliveredWork {
	var work marshal.UndeliveredWork
	tip := func(branch string) string {
		commit, err := gitMarshalStdout(ctx, s.Repository, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
		if err != nil {
			return ""
		}
		return commit
	}
	unmerged := map[string]marshal.Task{}
	merged := false
	for _, t := range run.Tasks {
		if t.State == marshal.Merged {
			merged = true
		} else {
			unmerged[t.PlanTaskID] = t
		}
	}
	if branch := integrationBranch(runID, run); merged && tip(branch) != "" {
		work.Integration = branch
	}
	named := map[string]bool{}
	addBranch := func(branch, base string) {
		commit := tip(branch)
		if base == "" || commit == "" || named[commit] {
			return
		}
		if ahead, err := gitMarshalStdout(ctx, s.Repository, "rev-list", "--count", base+".."+commit); err != nil || ahead == "0" {
			return
		}
		named[commit] = true
		work.Branches = append(work.Branches, branch)
	}
	addFolder := func(dir, base string) {
		if dir == "" {
			return
		}
		status, err := gitMarshalStdout(ctx, dir, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil {
			return
		}
		if branch, err := gitMarshalStdout(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
			addBranch(branch, base)
		}
		if len(hostgit.SourceStatusChanges(status)) == 0 {
			return
		}
		if rel, err := filepath.Rel(realDir(s.Repository), realDir(dir)); err == nil && !strings.HasPrefix(rel, "..") {
			dir = rel
		}
		if !slices.Contains(work.Folders, dir) {
			work.Folders = append(work.Folders, dir)
		}
	}
	for _, t := range run.Tasks {
		if _, ok := unmerged[t.PlanTaskID]; !ok {
			continue
		}
		base := cmp.Or(t.BaseCommit, run.BaseCommit)
		if t.ResultCommit != "" || t.FailedAttemptCommit != "" {
			addBranch(t.Branch, base)
		}
		addFolder(t.KeptWork, base)
	}
	if s.runtime == nil {
		return work
	}
	// Every attempt keeps its own worktree, also one the owner stopped
	// before the task started again.
	parts, err := s.runtime.process05Runs(ctx, run)
	if err != nil || len(parts) == 0 {
		return work
	}
	all, err := s.runtime.Execution().ListRuns(ctx)
	if err != nil {
		return work
	}
	for _, part := range all {
		if part.RunID != parts[0].RunID && part.ParentRunID != parts[0].RunID {
			continue
		}
		for _, id := range slices.Sorted(maps.Keys(part.Tasks)) {
			if t, ok := unmerged[id]; ok {
				addFolder(part.Tasks[id].WorktreePath, cmp.Or(part.Tasks[id].BaseCommit, t.BaseCommit, run.BaseCommit))
			}
		}
	}
	return work
}
