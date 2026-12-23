package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// In Auto every attempt of a task has a folder of its own, its lane, and in
// Manual a stopped build starts again in a new worktree. What the owner does in a
// folder he has taken over is saved when the next attempt is dispatched, and every
// new folder from then on starts with it, until the task is merged. The folder
// itself stays as the owner left it.

func laneRoot(repository string) string {
	return filepath.Join(repository, statepath.DirName, "branches")
}

// workerLane is the folder in which the execution of a plan ran this worker, and
// the commit it started from. Its attempt record names another one, into which
// Marshal takes the finished work. It is empty for a worker without a lane.
func (r *Runtime) workerLane(ctx context.Context, worker NativeAgentRecord) (marshal.OwnerFolder, error) {
	if worker.ExecutionRunID == "" {
		return marshal.OwnerFolder{}, nil
	}
	service := r.Execution()
	if service == nil {
		return marshal.OwnerFolder{}, model.ErrUnavailable
	}
	run, err := service.GetRun(ctx, worker.ExecutionRunID)
	if err != nil {
		return marshal.OwnerFolder{}, fmt.Errorf("the folder of this worker is not known: %w", err)
	}
	task := run.Tasks[worker.TaskID]
	lane := marshal.OwnerFolder{Path: cmp.Or(task.WorktreePath, task.LastWorktree), BaseCommit: cmp.Or(task.BaseCommit, run.BaseCommit)}
	if lane.Path == "" || lane.BaseCommit == "" || realDir(filepath.Dir(lane.Path)) != realDir(laneRoot(r.ProjectRoot())) {
		return marshal.OwnerFolder{}, fmt.Errorf("%w: the folder of this worker is not known", model.ErrNotFound)
	}
	return lane, nil
}

// keepOwnerFolder records that the owner works in this folder of the task. It
// tells whether that is new: an earlier take-over can have recorded it.
func (s *MarshalService) keepOwnerFolder(ctx context.Context, runID, taskID string, lane marshal.OwnerFolder) (added bool, err error) {
	err = s.changeOwnerWork(ctx, runID, taskID, func(work *marshal.OwnerWork) bool {
		added = !slices.ContainsFunc(work.Folders, func(f marshal.OwnerFolder) bool { return f.Path == lane.Path })
		if added {
			work.Folders = append(work.Folders, lane)
		}
		return added
	})
	return added && err == nil, err
}

// forgetOwnerFolder takes back a folder in which the owner never worked, because
// the conversation did not open. One that was saved since then stays.
func (s *MarshalService) forgetOwnerFolder(ctx context.Context, runID, taskID, path string) error {
	return s.changeOwnerWork(ctx, runID, taskID, func(work *marshal.OwnerWork) bool {
		known := len(work.Folders)
		work.Folders = slices.DeleteFunc(work.Folders, func(f marshal.OwnerFolder) bool { return f.Path == path && f.Commit == "" })
		return len(work.Folders) != known
	})
}

func (s *MarshalService) changeOwnerWork(ctx context.Context, runID, taskID string, change func(*marshal.OwnerWork) bool) error {
	for try := 0; ; try++ {
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		i := taskIndex(run, taskID)
		if i < 0 {
			return fmt.Errorf("%w: the task of this worker is not in its run", model.ErrNotFound)
		}
		work := marshal.OwnerWork{}
		if known := run.Tasks[i].OwnerWork; known != nil {
			work = *known
		}
		work.Folders = slices.Clone(work.Folders)
		if !change(&work) {
			return nil
		}
		run.Tasks = slices.Clone(run.Tasks)
		run.Tasks[i].OwnerWork = &work
		if len(work.Folders) == 0 && work.Commit == "" {
			run.Tasks[i].OwnerWork = nil
		}
		// The stop of the worker can still be saving its end.
		if err = s.save(ctx, runID, run, rev); !errors.Is(err, model.ErrConflict) || try == 20 {
			return err
		}
	}
}

// saveOwnerWork saves the taken-over folders of a task before its next worker
// starts. The caller holds claimTask, so no conversation of the owner is open
// there. When the work cannot be saved the run stops: no worker starts without it.
func (s *MarshalService) saveOwnerWork(ctx context.Context, runID string, run marshal.Run, rev int64, i int) (marshal.Run, int64, error) {
	t := run.Tasks[i]
	work, err := s.snapshotOwnerWork(ctx, runID, t)
	if err != nil {
		if ctx.Err() != nil {
			return run, rev, err
		}
		reason := "Marshal could not take over what you did in " + t.PlanTaskID + ", so it started no worker. Your files are still in " + s.ownerFolders(t) + "."
		next := "Continue tries again."
		if errors.Is(err, worktree.ErrWorkConflicts) {
			reason = "You changed the same lines of " + t.PlanTaskID + " in two folders, so Marshal started no worker. Your files are still in " + s.ownerFolders(t) + "."
			next = "Make those lines the same in both folders, then choose Continue."
		}
		stopped := run
		pauseMarshal(&stopped, marshal.Pause{Reason: reason, Resolutions: []string{next}, Detail: boundedRedacted(err.Error(), runNoticeDetailLimit),
			ResumeState: run.State, Code: marshal.CodeFailedAttemptRecovery, Action: marshal.PauseResume, TaskID: t.PlanTaskID})
		return run, rev, errors.Join(errors.New(reason), err, s.save(ctx, runID, stopped, rev))
	}
	if work.Commit == t.OwnerWork.Commit && slices.Equal(work.Folders, t.OwnerWork.Folders) {
		return run, rev, nil
	}
	changed := work.Commit != t.OwnerWork.Commit && work.Commit != work.BaseCommit
	run.Tasks = slices.Clone(run.Tasks)
	run.Tasks[i].OwnerWork = &work
	if err := s.save(ctx, runID, run, rev); err != nil {
		return run, rev, err
	}
	if changed && s.RecordActivity != nil {
		s.RecordActivity(firstNonEmpty(strings.TrimSpace(t.Title), t.PlanTaskID) + ": the next worker starts with the files as you left them.")
	}
	return run, rev + 1, nil
}

func (s *MarshalService) snapshotOwnerWork(ctx context.Context, runID string, t marshal.Task) (marshal.OwnerWork, error) {
	work := *t.OwnerWork
	work.Folders = slices.Clone(work.Folders)
	// A lane taken over since the last attempt started with everything saved
	// until then, so it replaces that. A change in an older one is added to it.
	order := func(f marshal.OwnerFolder) int {
		switch f.Commit {
		case "":
			return 0
		case work.Commit:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(work.Folders, func(a, b marshal.OwnerFolder) int { return cmp.Compare(order(a), order(b)) })
	for i := range work.Folders {
		f := &work.Folders[i]
		if _, err := os.Lstat(f.Path); errors.Is(err, fs.ErrNotExist) {
			// The owner removed it. What was saved of it before still counts.
			if f.Commit == "" && s.RecordActivity != nil {
				s.RecordActivity(t.PlanTaskID + ": the folder you had taken over is gone, so nothing of it is carried on.")
			}
			continue
		}
		root := s.Worktrees
		if realDir(filepath.Dir(f.Path)) == realDir(laneRoot(s.Repository)) {
			root = laneRoot(s.Repository)
		}
		folders := worktree.New(s.Repository, root)
		commit, err := folders.Snapshot(ctx, f.Path, f.BaseCommit, f.Commit)
		if err != nil {
			return work, err
		}
		switch f.Commit {
		case commit:
			continue
		case "":
			work.BaseCommit, work.Commit = f.BaseCommit, commit
		case work.Commit:
			work.Commit = commit
		default:
			if work.Commit, err = folders.Join(ctx, work.BaseCommit, work.Commit, f.Commit, commit); err != nil {
				return work, err
			}
		}
		f.Commit = commit
		for _, saved := range []string{commit, work.Commit} {
			if err := pinPriorResult(ctx, s.Repository, runID, t.PlanTaskID, saved); err != nil {
				return work, err
			}
		}
	}
	return work, nil
}

func (s *MarshalService) ownerFolders(t marshal.Task) string {
	var names []string
	for _, f := range t.OwnerWork.Folders {
		name := f.Path
		if rel, err := filepath.Rel(realDir(s.Repository), realDir(f.Path)); err == nil {
			name = rel
		}
		names = append(names, name)
	}
	return strings.Join(names, " and ")
}

// ownerReplay is the owner's work for an attempt that starts from onto, or nil.
func ownerReplay(t marshal.Task, onto string) *worktree.Replay {
	if t.OwnerWork == nil || t.OwnerWork.Commit == "" || t.OwnerWork.Commit == t.OwnerWork.BaseCommit {
		return nil
	}
	return &worktree.Replay{Base: t.OwnerWork.BaseCommit, Result: t.OwnerWork.Commit, Onto: onto, Owner: true}
}

const leftOutNames = 5

// ownerFilesLeftOut names the files of a taken-over folder that are not among the
// files of the hand-in, and where they are kept. A task may only change its own
// files, so the worker takes others out: the owner has to know.
func (s *MarshalService) ownerFilesLeftOut(ctx context.Context, t marshal.Task, handedIn []string) string {
	if ownerReplay(t, "") == nil {
		return ""
	}
	kept := "in " + s.ownerFolders(t) + " and in commit " + shortCommit(t.OwnerWork.Commit)
	changed, err := gitMarshalStdout(ctx, s.Repository, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", t.OwnerWork.BaseCommit, t.OwnerWork.Commit)
	if err != nil {
		return "Marshal could not check whether all files of the folder you took over are in this work; they are kept " + kept
	}
	var names []string
	for _, name := range strings.Split(changed, "\x00") {
		if name != "" && !slices.Contains(handedIn, name) {
			names = append(names, cleanFileName(name))
		}
	}
	if len(names) == 0 {
		return ""
	}
	are, they := " is", "it is"
	if len(names) > 1 {
		are, they = " are", "they are"
	}
	if more := len(names) - leftOutNames; more > 0 {
		names = append(names[:leftOutNames], fmt.Sprintf("%d more", more))
	}
	return strings.Join(names, ", ") + " from the folder you took over" + are + " not in this work; " + they + " kept " + kept
}

func cleanFileName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, name)
}
