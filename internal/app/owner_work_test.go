package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// What the owner did in a lane he has taken over is in the lane of the next
// attempt, whether he committed it or not. His own lane stays as he left it, and a
// conversation he opens again in an older lane counts too, also when another task
// has been merged in between.
func TestOwnerWorkReachesTheNextLane(t *testing.T) {
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
	repo := diffTestRepo(t)
	base := marshalGit(t, repo, "rev-parse", "HEAD")
	lanes := worktree.New(repo, laneRoot(repo))
	s := &MarshalService{Repository: repo}
	lane := func(name string) string {
		t.Helper()
		made, err := lanes.Prepare(t.Context(), model.WorktreeRequest{TaskID: "TASK-" + name, Branch: "marshal/" + name, BaseCommit: base})
		if err != nil {
			t.Fatal(err)
		}
		return made.Path
	}
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	task := marshal.Task{PlanTaskID: "one", OwnerWork: &marshal.OwnerWork{}}
	save := func() {
		t.Helper()
		work, err := s.snapshotOwnerWork(t.Context(), "run", task)
		if err != nil {
			t.Fatal(err)
		}
		task.OwnerWork = &work
	}
	next := func(name string, want map[string]string) string {
		t.Helper()
		dir, replay := lane(name), ownerReplay(task, base)
		if replay == nil {
			t.Fatal("the owner's work was left behind")
		}
		if err := lanes.ApplyReplay(t.Context(), dir, *replay); err != nil {
			t.Fatal(err)
		}
		for file, text := range want {
			if got, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(got) != text {
				t.Fatalf("%s in %s: %q %v", file, name, got, err)
			}
		}
		return dir
	}

	first := lane("first")
	task.OwnerWork.Folders = []marshal.OwnerFolder{{Path: first, BaseCommit: base}}
	save()
	if ownerReplay(task, base) != nil {
		t.Fatal("an unchanged lane has nothing to carry")
	}
	write(first, "committed.txt", "one\n")
	marshalGit(t, first, "add", "committed.txt")
	marshalGit(t, first, "commit", "-m", "by the owner")
	write(first, "new.txt", "two\n")
	before := marshalGit(t, first, "status", "--porcelain")
	save()
	saved := task.OwnerWork.Commit
	if save(); task.OwnerWork.Commit != saved {
		t.Fatal("nothing changed, but another commit was made")
	}
	if after := marshalGit(t, first, "status", "--porcelain"); after != before {
		t.Fatalf("the owner's lane was changed: %q, before %q", after, before)
	}
	second := next("second", map[string]string{"committed.txt": "one\n", "new.txt": "two\n"})

	write(second, "later.txt", "three\n")
	task.OwnerWork.Folders = append(task.OwnerWork.Folders, marshal.OwnerFolder{Path: second, BaseCommit: base})
	save()
	write(first, "again.txt", "four\n")
	save()
	write(repo, "sibling.txt", "five\n")
	marshalGit(t, repo, "add", "sibling.txt")
	marshalGit(t, repo, "commit", "-m", "another task")
	base = marshalGit(t, repo, "rev-parse", "HEAD")
	next("third", map[string]string{"committed.txt": "one\n", "new.txt": "two\n", "later.txt": "three\n", "again.txt": "four\n", "sibling.txt": "five\n"})

	if told := s.ownerFilesLeftOut(t.Context(), task, []string{"again.txt", "committed.txt", "later.txt"}); !strings.HasPrefix(told, "new.txt from the folder you took over is not in this work; it is kept in ") || !strings.HasSuffix(told, shortCommit(task.OwnerWork.Commit)) {
		t.Fatalf("a file left out is told as %q", told)
	}
	if told := s.ownerFilesLeftOut(t.Context(), task, []string{"again.txt", "committed.txt", "later.txt", "new.txt"}); told != "" {
		t.Fatalf("nothing is left out, but told: %q", told)
	}
}
