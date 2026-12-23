package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
)

var taskIDPattern = regexp.MustCompile(`^TASK-[A-Za-z0-9._-]+$`)

type Manager struct {
	repository string
	root       string
}

func New(repository, root string) *Manager {
	return &Manager{repository: repository, root: root}
}

func (m *Manager) Prepare(ctx context.Context, request model.WorktreeRequest) (model.Worktree, error) {
	if !taskIDPattern.MatchString(request.TaskID) || request.Branch == "" || request.BaseCommit == "" {
		return model.Worktree{}, fmt.Errorf("%w: incomplete worktree request", model.ErrInvalid)
	}
	repository, err := canonicalPath(m.repository)
	if err != nil {
		return model.Worktree{}, err
	}
	discovered, err := m.git(ctx, repository, "rev-parse", "--show-toplevel")
	if err != nil {
		return model.Worktree{}, err
	}
	discovered, err = canonicalPath(discovered)
	if err != nil {
		return model.Worktree{}, err
	}
	if discovered != repository {
		return model.Worktree{}, fmt.Errorf("%w: repository root mismatch", model.ErrConflict)
	}
	if _, err := m.git(ctx, repository, "rev-parse", "--verify", request.BaseCommit+"^{commit}"); err != nil {
		return model.Worktree{}, fmt.Errorf("%w: base commit is unavailable: %v", model.ErrConflict, err)
	}
	if err := os.MkdirAll(m.root, 0o700); err != nil {
		return model.Worktree{}, fmt.Errorf("create worktree root: %w", err)
	}
	if err := os.Chmod(m.root, 0o700); err != nil {
		return model.Worktree{}, fmt.Errorf("secure worktree root: %w", err)
	}
	target := filepath.Join(m.root, request.TaskID)
	if !pathWithin(m.root, target) {
		return model.Worktree{}, fmt.Errorf("%w: worktree target escapes root", model.ErrInvalid)
	}
	release, err := lockTarget(ctx, target)
	if err != nil {
		return model.Worktree{}, err
	}
	defer release()
	if err := m.clearUnfinished(ctx, repository, target, request); err != nil {
		return model.Worktree{}, err
	}
	if _, err := os.Lstat(target); err == nil {
		state, inspectErr := m.Inspect(ctx, target)
		if inspectErr != nil {
			return model.Worktree{}, fmt.Errorf("%w: preserve unexpected target %s: %v", model.ErrConflict, target, inspectErr)
		}
		if request.Continue && state.Branch == request.Branch && state.HEAD != request.BaseCommit {
			// Commits of the earlier attempt are kept when they build on the base.
			if _, err := m.git(ctx, repository, "merge-base", "--is-ancestor", request.BaseCommit, state.HEAD); err == nil {
				return model.Worktree{TaskID: request.TaskID, Path: state.Path, Branch: state.Branch, HEAD: state.HEAD, Dirty: state.Dirty}, nil
			}
			// A merge of the base into the earlier attempt's work that
			// stopped on a conflict is left for the worker to resolve.
			if merging, err := m.git(ctx, target, "rev-parse", "-q", "--verify", "MERGE_HEAD"); err == nil && strings.TrimSpace(merging) == request.BaseCommit {
				return model.Worktree{TaskID: request.TaskID, Path: state.Path, Branch: state.Branch, HEAD: state.HEAD, Dirty: true}, nil
			}
		}
		if state.Branch != request.Branch || state.HEAD != request.BaseCommit {
			return model.Worktree{}, fmt.Errorf("%w: existing worktree identity differs", model.ErrConflict)
		}
		if state.Dirty && request.Continue {
			return model.Worktree{TaskID: request.TaskID, Path: state.Path, Branch: state.Branch, HEAD: state.HEAD, Dirty: true}, nil
		}
		if state.Dirty {
			return model.Worktree{}, fmt.Errorf("%w: existing task worktree", model.ErrDirtyWorktree)
		}
		return model.Worktree{TaskID: request.TaskID, Path: state.Path, Branch: state.Branch, HEAD: state.HEAD}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return model.Worktree{}, fmt.Errorf("inspect worktree target: %w", err)
	}
	// Another task's worktree can be on its way at the same time. A branch that
	// a refused attempt leaves is at the base commit, and create attaches it.
	if err := hostgit.AwaitRegistrations(ctx, func() error { return m.create(ctx, repository, target, request) }); err != nil {
		return model.Worktree{}, err
	}
	state, err := m.Inspect(ctx, target)
	if err != nil {
		return model.Worktree{}, err
	}
	return model.Worktree{TaskID: request.TaskID, Path: state.Path, Branch: state.Branch, HEAD: state.HEAD, Dirty: state.Dirty}, nil
}

// Resume attaches a task branch only when it still points at the recorded result.
func (m *Manager) Resume(ctx context.Context, request model.WorktreeRequest) (model.Worktree, error) {
	if !taskIDPattern.MatchString(request.TaskID) || request.Branch == "" || request.BaseCommit == "" {
		return model.Worktree{}, fmt.Errorf("%w: incomplete resume request", model.ErrInvalid)
	}
	repository, err := canonicalPath(m.repository)
	if err != nil {
		return model.Worktree{}, err
	}
	branchHead, err := m.git(ctx, repository, "rev-parse", "--verify", "refs/heads/"+request.Branch+"^{commit}")
	if err != nil || branchHead != request.BaseCommit {
		return model.Worktree{}, fmt.Errorf("%w: task branch moved from recorded commit", model.ErrConflict)
	}
	if err := os.MkdirAll(m.root, 0o700); err != nil {
		return model.Worktree{}, err
	}
	target := filepath.Join(m.root, request.TaskID)
	release, err := lockTarget(ctx, target)
	if err != nil {
		return model.Worktree{}, err
	}
	defer release()
	if err := m.clearUnfinished(ctx, repository, target, request); err != nil {
		return model.Worktree{}, err
	}
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		if err := m.create(ctx, repository, target, request); err != nil {
			return model.Worktree{}, err
		}
	} else if err != nil {
		return model.Worktree{}, err
	}
	state, err := m.Inspect(ctx, target)
	if err != nil {
		return model.Worktree{}, err
	}
	if state.Branch != request.Branch || state.HEAD != request.BaseCommit || state.Dirty {
		return model.Worktree{}, fmt.Errorf("%w: task worktree differs from recorded result", model.ErrConflict)
	}
	return model.Worktree{TaskID: request.TaskID, Path: state.Path, Branch: state.Branch, HEAD: state.HEAD}, nil
}

func (m *Manager) Inspect(ctx context.Context, path string) (model.WorktreeState, error) {
	if err := hostgit.RestoreRepository(m.repository, path); err != nil {
		return model.WorktreeState{}, err
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		return model.WorktreeState{}, err
	}
	if !pathWithin(m.root, canonical) {
		return model.WorktreeState{}, fmt.Errorf("%w: worktree lies outside runtime root", model.ErrConflict)
	}
	root, err := m.git(ctx, canonical, "rev-parse", "--show-toplevel")
	if err != nil {
		return model.WorktreeState{}, err
	}
	root, err = canonicalPath(root)
	if err != nil {
		return model.WorktreeState{}, err
	}
	if root != canonical {
		return model.WorktreeState{}, fmt.Errorf("%w: path is not a worktree root", model.ErrConflict)
	}
	branch, err := m.git(ctx, canonical, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return model.WorktreeState{}, err
	}
	head, err := m.git(ctx, canonical, "rev-parse", "HEAD")
	if err != nil {
		return model.WorktreeState{}, err
	}
	status, err := m.git(ctx, canonical, "status", "--porcelain=v1", "--untracked-files=normal")
	if err != nil {
		return model.WorktreeState{}, err
	}
	return model.WorktreeState{Path: canonical, Branch: branch, HEAD: head, Dirty: status != ""}, nil
}

func (m *Manager) Remove(ctx context.Context, worktree model.Worktree) error {
	state, err := m.Inspect(ctx, worktree.Path)
	if err != nil {
		return err
	}
	if state.Dirty {
		return fmt.Errorf("%w: refusing to remove %s", model.ErrDirtyWorktree, state.Path)
	}
	if worktree.Branch != state.Branch {
		return fmt.Errorf("%w: worktree branch changed", model.ErrConflict)
	}
	if _, err := m.git(ctx, m.repository, "worktree", "remove", state.Path); err != nil {
		return fmt.Errorf("remove clean task worktree: %w", err)
	}
	return nil
}

// RemoveFinished removes a task checkout with no source changes. Like
// delivery cleanup, it allows ignored files and disposable build caches.
// The caller must confirm the task's worker has exited.
func (m *Manager) RemoveFinished(ctx context.Context, worktree model.Worktree) error {
	state, err := m.Inspect(ctx, worktree.Path)
	if err != nil {
		return err
	}
	if worktree.Branch != state.Branch {
		return fmt.Errorf("%w: worktree branch changed", model.ErrConflict)
	}
	status, err := m.git(ctx, state.Path, "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if len(hostgit.SourceStatusChanges(status)) > 0 {
		return fmt.Errorf("%w: refusing to remove %s", model.ErrDirtyWorktree, state.Path)
	}
	if _, err := m.git(ctx, m.repository, "worktree", "remove", "--force", state.Path); err != nil {
		return fmt.Errorf("remove finished task worktree: %w", err)
	}
	return nil
}

// Checkouts lists the worktrees Git has registered under the manager's root,
// each with its branch, that are still on disk.
func (m *Manager) Checkouts(ctx context.Context) ([]model.Worktree, error) {
	root, err := canonicalPath(m.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	list, err := m.registrations(ctx, m.repository)
	if err != nil {
		return nil, err
	}
	var found []model.Worktree
	for _, r := range list {
		branch, onBranch := strings.CutPrefix(r.branch, "refs/heads/")
		path, err := canonicalPath(r.path)
		if err != nil || !onBranch || filepath.Dir(path) != root {
			continue
		}
		found = append(found, model.Worktree{TaskID: filepath.Base(path), Path: path, Branch: branch})
	}
	return found, nil
}

// git runs the manager's git commands with repository hooks disabled. Task
// worktrees hold worker-written content; creating or reattaching one must
// not run a post-checkout hook a worker could have configured.
func (m *Manager) git(ctx context.Context, directory string, args ...string) (string, error) {
	if len(args) < 2 || args[0] != "worktree" || args[1] != "list" {
		return m.gitOnce(ctx, directory, args...)
	}
	var output string
	err := hostgit.AwaitRegistrations(ctx, func() (err error) {
		output, err = m.gitOnce(ctx, directory, args...)
		return err
	})
	return output, err
}

func (m *Manager) gitOnce(ctx context.Context, directory string, args ...string) (string, error) {
	cmd, err := hostgit.Command(ctx, directory, args...)
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(stderr.Bytes()))
	}
	return strings.TrimSpace(string(output)), nil
}

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("make path absolute: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve path %s: %w", absolute, err)
	}
	return resolved, nil
}

func pathWithin(root, candidate string) bool {
	rootAbsolute, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	candidateAbsolute, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(rootAbsolute, candidateAbsolute)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// CalculateDirectorySize returns the total file size in bytes for the specified directory path.
func CalculateDirectorySize(path string) (int64, error) {
	var totalSize int64
	err := filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			totalSize += info.Size()
		}
		return nil
	})
	return totalSize, err
}

type RetentionState string

const (
	RetentionActive         RetentionState = "active"
	RetentionReviewRetained RetentionState = "review-retained"
	RetentionMergedCleanup  RetentionState = "merged-cleanup"
	RetentionFailedDebug    RetentionState = "failed-retained-for-debug"
	RetentionExpired        RetentionState = "expired"
)

type GCRequest struct {
	DryRun       bool                        `json:"dry_run"`
	TTL          time.Duration               `json:"ttl"`
	ActiveLeases []string                    `json:"active_leases,omitempty"`
	TaskStatuses map[string]model.TaskStatus `json:"task_statuses,omitempty"`
}

type GCResult struct {
	InspectedCount int      `json:"inspected_count"`
	CleanedPaths   []string `json:"cleaned_paths,omitempty"`
	RetainedPaths  []string `json:"retained_paths,omitempty"`
	SkippedDirty   []string `json:"skipped_dirty,omitempty"`
	Errors         []string `json:"errors,omitempty"`
}

func (m *Manager) GC(ctx context.Context, req GCRequest) (GCResult, error) {
	result := GCResult{}
	entries, err := os.ReadDir(m.root)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("read worktrees root: %w", err)
	}

	activeLeaseMap := make(map[string]bool, len(req.ActiveLeases))
	for _, l := range req.ActiveLeases {
		activeLeaseMap[l] = true
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		result.InspectedCount++
		taskID := entry.Name()
		targetPath := filepath.Join(m.root, taskID)

		// 1. Active lease must never be removed
		if activeLeaseMap[taskID] {
			result.RetainedPaths = append(result.RetainedPaths, targetPath)
			continue
		}

		// A partial checkout that was set aside is a plain folder, kept.
		if strings.Contains(taskID, asideMark) {
			result.RetainedPaths = append(result.RetainedPaths, targetPath)
			continue
		}

		// 2. Inspect worktree git state
		state, err := m.Inspect(ctx, targetPath)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: inspect failed: %v", targetPath, err))
			result.RetainedPaths = append(result.RetainedPaths, targetPath)
			continue
		}

		// 3. Dirty uncommitted worktree must never be deleted (fail-closed)
		if state.Dirty {
			result.SkippedDirty = append(result.SkippedDirty, targetPath)
			result.RetainedPaths = append(result.RetainedPaths, targetPath)
			continue
		}

		// 4. Only an explicit terminal task status authorizes cleanup.
		status, hasStatus := req.TaskStatuses[taskID]
		canClean := false

		if hasStatus {
			switch status {
			case model.TaskMerged, model.TaskCancelled, model.TaskSuperseded:
				canClean = true
			case model.TaskWorking, model.TaskReview, model.TaskQA, model.TaskSecurityReview, model.TaskReadyToMerge:
				canClean = false
			default:
				canClean = false
			}
		}

		// Age does not establish disposability. Unknown identities include
		// Marshal task, integration and canonical lane artifacts that legacy
		// task rows cannot classify. Retain them until their owner explicitly
		// supplies a terminal cleanup disposition, regardless of TTL.

		if canClean {
			if !req.DryRun {
				if err := m.Remove(ctx, model.Worktree{Path: state.Path, Branch: state.Branch}); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("%s: remove failed: %v", targetPath, err))
					result.RetainedPaths = append(result.RetainedPaths, targetPath)
					continue
				}
			}
			result.CleanedPaths = append(result.CleanedPaths, targetPath)
		} else {
			result.RetainedPaths = append(result.RetainedPaths, targetPath)
		}
	}

	return result, nil
}

// RecoveryRefPrefix holds tips from interrupted checkouts.
const RecoveryRefPrefix = "refs/marshal-recovery/"

// RetireInterrupted pins the committed tip and returns the path of any
// checkout that must stay in place. Removal requires both worker exit proof
// and a clean worktree, including ignored files.
func (m *Manager) RetireInterrupted(ctx context.Context, request model.WorktreeRequest, workerGone bool) (string, error) {
	if !taskIDPattern.MatchString(request.TaskID) || request.Branch == "" || request.BaseCommit == "" {
		return "", fmt.Errorf("%w: incomplete interrupted worktree identity", model.ErrInvalid)
	}
	ref := "refs/heads/" + request.Branch
	if _, err := m.git(ctx, m.repository, "check-ref-format", ref); err != nil {
		return "", err
	}
	target := filepath.Join(m.root, request.TaskID)
	path, err := listed(target)
	if err != nil {
		return "", err
	}
	if workerGone {
		// A checkout that was cut off before any worker had it does not count.
		release, err := lockTarget(ctx, target)
		if err != nil {
			return "", err
		}
		defer release()
		repository, err := canonicalPath(m.repository)
		if err != nil {
			return "", err
		}
		if err := m.clearUnfinished(ctx, repository, target, request); err != nil {
			return "", err
		}
	}
	list, err := m.registrations(ctx, m.repository)
	if err != nil {
		return "", err
	}
	checkedOut := false
	for _, r := range list {
		if r.branch != ref {
			continue
		}
		if r.path != path {
			return "", fmt.Errorf("%w: interrupted branch has another checkout", model.ErrConflict)
		}
		checkedOut = true
	}
	var kept string
	if info, err := os.Lstat(target); err == nil {
		if !checkedOut || !info.IsDir() {
			return "", fmt.Errorf("%w: unexpected interrupted worktree path", model.ErrConflict)
		}
		state, err := m.Inspect(ctx, target)
		if err != nil {
			return "", err
		}
		if state.Branch != request.Branch {
			return "", fmt.Errorf("%w: interrupted worktree identity differs", model.ErrConflict)
		}
		status, err := m.git(ctx, target, "status", "--porcelain=v1", "--untracked-files=all", "--ignored", "--ignore-submodules=none")
		if err != nil {
			return "", err
		}
		if !workerGone || state.Dirty || status != "" {
			kept = target
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	head, err := m.git(ctx, m.repository, "rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && !checkedOut {
			return "", nil
		}
		return "", err
	}
	archive := RecoveryRefPrefix + request.Branch + "/" + head
	if _, err := m.git(ctx, m.repository, "update-ref", archive, head); err != nil {
		return "", err
	}
	if kept != "" {
		return kept, nil
	}
	if checkedOut {
		if !workerGone {
			return "", nil
		}
		if _, err := m.git(ctx, m.repository, "worktree", "remove", target); err != nil {
			return "", err
		}
	}
	if !workerGone {
		return "", nil
	}
	_, err = m.git(ctx, m.repository, "update-ref", "-d", ref, head)
	return "", err
}
