//go:build !governed

package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// takenOverTask is a run with one task whose folders the owner has taken over.
func takenOverTask(t *testing.T, folders ...string) (s *MarshalService, paths []string, told *[]string) {
	t.Helper()
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
	repo := diffTestRepo(t)
	base := marshalGit(t, repo, "rev-parse", "HEAD")
	lanes := worktree.New(repo, laneRoot(repo))
	task := marshal.Task{PlanTaskID: "T01", State: marshal.Queued, OwnerWork: &marshal.OwnerWork{}}
	for _, name := range folders {
		made, err := lanes.Prepare(t.Context(), model.WorktreeRequest{TaskID: "TASK-" + name, Branch: "marshal/" + name, BaseCommit: base})
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, made.Path)
		task.OwnerWork.Folders = append(task.OwnerWork.Folders, marshal.OwnerFolder{Path: made.Path, BaseCommit: base})
	}
	s = safetyTestService(t, marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{task}})
	s.Repository = repo
	told = new([]string)
	s.RecordActivity = func(line string) { *told = append(*told, line) }
	return s, paths, told
}

func saveOwnerWorkOf(t *testing.T, s *MarshalService) (saved marshal.Run, err error) {
	t.Helper()
	run, rev, err := s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.saveOwnerWork(t.Context(), "run", run, rev, 0)
	saved, _, loadErr := s.load(t.Context(), "run")
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	return saved, err
}

// The same line changed in two folders: no worker starts, the run waits and
// names both folders. Continue goes on once the owner has made them the same.
func TestSameLineInTwoTakenOverFoldersWaitsForTheOwner(t *testing.T) {
	s, dirs, _ := takenOverTask(t, "first", "second")
	diffTestWrite(t, dirs[0], "tracked", "one\n")
	if _, err := saveOwnerWorkOf(t, s); err != nil {
		t.Fatal(err)
	}
	diffTestWrite(t, dirs[1], "tracked", "two\n")
	diffTestWrite(t, dirs[0], "tracked", "three\n")
	saved, err := saveOwnerWorkOf(t, s)
	if err == nil {
		t.Fatal("a worker would start without the owner's work")
	}
	p := saved.Pause
	if saved.State != marshal.AwaitingUser || p == nil || p.TaskID != "T01" || p.Action != marshal.PauseResume || p.ResumeState != marshal.Dispatching {
		t.Fatalf("the run is %s, pause %+v", saved.State, p)
	}
	if !strings.HasPrefix(p.Reason, "You changed the same lines of T01 in two folders, so Marshal started no worker.") ||
		!strings.Contains(p.Reason, filepath.Base(dirs[0])) || !strings.Contains(p.Reason, filepath.Base(dirs[1])) ||
		!slices.Equal(p.Resolutions, []string{"Make those lines the same in both folders, then choose Continue."}) {
		t.Errorf("the owner reads %q, %q", p.Reason, p.Resolutions)
	}
	for i, want := range []string{"three\n", "two\n"} {
		if got, err := os.ReadFile(filepath.Join(dirs[i], "tracked")); err != nil || string(got) != want {
			t.Errorf("the owner's folder %d has %q, %v", i, got, err)
		}
	}
}

// A folder that the owner removed carries nothing on when nothing of it was
// saved, and what was saved of it when something was.
func TestRemovedTakenOverFolder(t *testing.T) {
	const gone = "T01: the folder you had taken over is gone, so nothing of it is carried on."
	for _, savedBefore := range []bool{false, true} {
		s, dirs, told := takenOverTask(t, "first")
		diffTestWrite(t, dirs[0], "tracked", "one\n")
		if savedBefore {
			if _, err := saveOwnerWorkOf(t, s); err != nil {
				t.Fatal(err)
			}
		}
		*told = nil
		if err := os.Rename(dirs[0], filepath.Join(t.TempDir(), "elsewhere")); err != nil {
			t.Fatal(err)
		}
		saved, err := saveOwnerWorkOf(t, s)
		if err != nil || saved.Pause != nil {
			t.Fatalf("saved before %v: %v, pause %+v", savedBefore, err, saved.Pause)
		}
		if carried := ownerReplay(saved.Tasks[0], "x") != nil; carried != savedBefore {
			t.Errorf("saved before %v: carried on %v", savedBefore, carried)
		}
		if said := slices.Contains(*told, gone); said == savedBefore {
			t.Errorf("saved before %v: Activity says %q", savedBefore, *told)
		}
	}
}

// Work that cannot be saved starts no worker either, and Continue tries again.
func TestTakenOverWorkThatCannotBeSavedWaits(t *testing.T) {
	s, dirs, _ := takenOverTask(t, "first")
	if err := os.RemoveAll(dirs[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dirs[0], 0o700); err != nil { // no longer a worktree
		t.Fatal(err)
	}
	saved, err := saveOwnerWorkOf(t, s)
	if err == nil || saved.State != marshal.AwaitingUser || saved.Pause == nil ||
		!strings.HasPrefix(saved.Pause.Reason, "Marshal could not take over what you did in T01, so it started no worker. Your files are still in ") ||
		!slices.Equal(saved.Pause.Resolutions, []string{"Continue tries again."}) || saved.Pause.Detail == "" {
		t.Fatalf("%v: %s %+v", err, saved.State, saved.Pause)
	}
}
