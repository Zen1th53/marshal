//go:build external

package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// older makes a branch as an older Marshal did, with a file of its own, and goes back.
func (b *bench) older(branch, from, file string) {
	b.t.Helper()
	b.git("checkout", "-q", "-b", branch, from)
	put(b.t, b.repo, file, file+"\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", filepath.Base(branch)+": Make "+file)
	b.git("checkout", "-q", "trunk")
}

// next is the head at the next start of Marshal.
func (b *bench) next() *Head {
	h := New()
	h.Connect(b.needs)
	b.t.Cleanup(h.Close)
	return h
}

const oldRun = "marshal/RUN-17/"

// autoRun leaves an Auto run of two tasks that were put together, as 1.0.8 does.
func (b *bench) autoRun() []string {
	b.older(oldRun+"prices", "trunk", "prices.txt")
	b.git("branch", "marshal/lane-0a/prices", oldRun+"prices")
	b.older(oldRun+"about", "trunk", "about.txt")
	b.git("checkout", "-q", "-b", oldRun+"integration", oldRun+"prices")
	b.git("merge", "-q", "--no-edit", oldRun+"about")
	b.git("checkout", "-q", "trunk")
	return []string{oldRun + "prices", oldRun + "about", oldRun + "integration"}
}

// One run is told as one, with the one branch that has all of it, and never as closed.
func TestOneOlderRunIsOneSentence(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	e := Earlier{Mode: "auto", Auto: []EarlierRun{{ID: "RUN-17", Branches: b.autoRun()}}}
	notes := b.next().TakeEarlier(ctx, e).Notes
	if len(notes) != 2 || strings.Contains(notes[1], "closed") || !strings.HasSuffix(notes[1], "Its work is kept.") || strings.Contains(notes[1], oldRun) {
		t.Errorf("%q", notes)
	}
	if a := b.next().TakeEarlier(ctx, e); len(a.Notes)+len(a.Work)+len(a.WorkText) != 0 {
		t.Errorf("told again: %+v", a)
	}
	// Without a repository git tells nothing, and the run is told all the same.
	b.needs.Folder, b.needs.Store, e.Mode = t.TempDir(), memory(), ""
	if notes = b.next().TakeEarlier(ctx, e).Notes; len(notes) != 1 || !strings.HasSuffix(notes[0], "Its work is kept.") {
		t.Errorf("%q", notes)
	}
}

// While the older Marshal has the folder open its work is only told of. The first start
// after it tells and offers all.
func TestOlderStillOpen(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	e := Earlier{Mode: "auto", Held: true, Auto: []EarlierRun{{ID: "RUN-17", Branches: b.autoRun()}},
		Tasks: []EarlierTask{{ID: "p/later", Title: "Later"}}}
	b.older("marshal/RUN-18/hours", "trunk", "hours.txt")
	marks := []EarlierMark{{}, {WhileOpen: true, Run: "RUN-17"}, {WhileOpen: true}}
	for start, want := range []int{3, 2} { // the mode is told once
		a := b.next().TakeEarlier(ctx, e)
		if !slices.Equal(a.Marks, marks[3-want:]) {
			t.Errorf("start %d: %+v", start, a.Marks)
		}
		if len(a.Notes) != want || len(a.Work) != 0 || a.WorkText != "" ||
			!strings.Contains(a.Notes[want-2], "left alone here, because the older Marshal still has this folder open") || !strings.Contains(a.Notes[want-1], "hours.txt") {
			t.Errorf("start %d: %+v", start, a)
		}
	}
	if tasks, _ := b.Tasks(); len(tasks) != 0 {
		t.Errorf("taken over while it is open: %+v", tasks)
	}
	e.Held = false
	a := b.next().TakeEarlier(ctx, e)
	if len(a.Notes) != 2 || !strings.Contains(a.Notes[0], "not continued here") || len(a.Work) != 2 || a.Work[0].Auto == a.Work[1].Auto || strings.Contains(a.WorkText, "about") ||
		!slices.Equal(a.Marks, []EarlierMark{{Run: "RUN-17"}, {Tasks: true}}) {
		t.Errorf("%+v", a)
	}
	if a = b.next().TakeEarlier(ctx, e); len(a.Notes)+len(a.Work)+len(a.WorkText) != 0 {
		t.Errorf("told again: %+v", a)
	}
}

// Work that waits for a merge is named once and is one click away.
func TestOlderWorkWaits(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.older("marshal/RUN-1/merged", "trunk", "merged.txt")
	b.git("merge", "-q", "--no-ff", "--no-edit", "marshal/RUN-1/merged")
	b.older("marshal/RUN-2/hours", "trunk", "hours.txt")
	b.older("mine/own", "trunk", "own.txt")
	refs := b.git("for-each-ref")
	a := b.next().TakeEarlier(ctx, Earlier{Mode: "manual"})
	if len(a.Notes) != 0 || len(a.Work) != 1 || a.Work[0] != (EarlierWork{Branch: "marshal/RUN-2/hours", Title: "hours: Make hours.txt"}) || !strings.Contains(a.WorkText, "“hours: Make hours.txt”") {
		t.Fatalf("%+v", a)
	}
	told := New()
	needs := b.needs
	needs.Store = memory()
	told.Connect(needs)
	a = told.TakeEarlier(ctx, Earlier{Finished: []EarlierFinished{{"Merged", "marshal/RUN-1/merged"}, {"Hours", "marshal/RUN-2/hours"}, {"Gone", "marshal/RUN-3/gone"}}})
	if len(a.Work) != 1 || a.Work[0].Title != "Hours" || !a.Work[0].Done || !strings.HasPrefix(a.WorkText, "Finished work") || strings.Contains(a.WorkText, "Gone") {
		t.Errorf("%+v", a)
	}
	if d, err := b.BranchChanges(ctx, "marshal/RUN-2/hours"); err != nil || len(d.Files) != 1 || d.Added != 1 {
		t.Errorf("%+v %v", d, err)
	}
	if _, err := b.BranchChanges(ctx, "marshal/RUN-3/gone"); err == nil {
		t.Error("a branch that is not there was shown")
	}
	one, err := b.Bring(ctx, a.Work[0].Branch)
	if err != nil || one.State != RunFinished || one.Added != 1 {
		t.Errorf("%+v %v", one, err)
	}
	if b.git("for-each-ref") != refs {
		t.Error("a branch was changed")
	}
	if _, err := b.Accept(ctx, one.ID); err != nil || read(b.repo, "hours.txt") != "hours.txt\n" {
		t.Errorf("%v", err)
	}
	if a := b.next().TakeEarlier(ctx, Earlier{Mode: "manual"}); len(a.Notes)+len(a.Work)+len(a.WorkText) != 0 {
		t.Errorf("%+v", a)
	}
}

// What is left of dropped tasks does not hide the finished work.
func TestFinishedOlderWorkComesFirst(t *testing.T) {
	b := newBench(t)
	b.older("marshal/RUN-1/hours", "trunk", "hours.txt")
	t.Setenv("GIT_COMMITTER_DATE", "2099-01-01T00:00:00Z") // the others are newer
	for _, name := range []string{"a", "b", "c", "d"} {
		b.older("marshal/RUN-2/"+name, "trunk", name+".txt")
	}
	a := b.next().TakeEarlier(context.Background(), Earlier{Finished: []EarlierFinished{{"", "marshal/RUN-1/hours"}}})
	if len(a.Work) != 5 || !a.Work[0].Done || !strings.HasPrefix(a.WorkText, "Finished work of the older Marshal waits to be merged into your branch: “hours: Make hours.txt”. Other") || !strings.HasSuffix(a.WorkText, "and 1 more.") {
		t.Errorf("%+v", a)
	}
}

// Tasks that nobody has built are in the list once; one that the user drops stays away.
func TestOlderTasks(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	mine, _ := b.AddTask(Task{Title: "Mine"})
	e := Earlier{Tasks: []EarlierTask{{ID: "p/b", Title: "Second", After: []string{"p/a", "p/gone"}, Files: []string{"b/"}}, {ID: "p/a", Do: "First\nof all", After: []string{"p/b"}}}}
	if a := b.next().TakeEarlier(ctx, e); len(a.Notes) != 1 || !strings.HasPrefix(a.Notes[0], "2 tasks") {
		t.Errorf("%+v", a)
	}
	list, err := b.TaskList()
	if err != nil || len(list) != 3 || list[0].Task != mine || list[2].Task.Title != "First of all" || !slices.Equal(list[1].After, []string{list[2].Task.ID}) || len(list[2].After) != 0 || !slices.Equal(list[1].Files, []string{"b/"}) {
		t.Fatalf("%+v %v", list, err)
	}
	b.DropTask(list[2].Task.ID)
	if a := b.next().TakeEarlier(ctx, e); len(a.Notes) != 0 {
		t.Errorf("%+v", a)
	}
	if tasks, _ := b.Tasks(); len(tasks) != 2 {
		t.Errorf("%+v", tasks)
	}
}

// The work folders of an older Marshal are named, and nothing takes them away.
func TestOlderFoldersStay(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	path := filepath.Join(b.repo, ".marshal", "worktrees", "TASK-RUN-2-hours")
	b.older("marshal/RUN-2/hours", "trunk", "hours.txt")
	b.git("worktree", "add", "-q", path, "marshal/RUN-2/hours")
	os.MkdirAll(filepath.Join(b.repo, ".marshal", "branches", "other"), 0o700)
	all, err := b.Leftovers(ctx)
	if err != nil || len(all) != 1 || all[0].Size == 0 || all[0].Folder || !all[0].Older || all[0].Branch != "" || !strings.HasPrefix(all[0].Title, "A work folder of the older Marshal") {
		t.Fatalf("%+v %v", all, err)
	}
	done, err := b.RemoveLeftovers(ctx, []string{all[0].ID}, true, true)
	if err != nil || done.Folders+done.Branches != 0 || len(done.Kept) != 1 || read(path, "hours.txt") == "" {
		t.Errorf("%+v %v", done, err)
	}
}

// As long as the older Marshal is open, its work is named with the reason why it is not
// offered, each work once.
func TestHeldBranchesAreExplained(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.autoRun()
	b.older("marshal/RUN-18/hours", "trunk", "hours.txt")
	if said, err := b.BranchesHeld(ctx); said != "" || err != nil {
		t.Errorf("%q %v", said, err)
	}
	b.OlderOpen(true)
	said, err := b.BranchesHeld(ctx)
	if err != nil || strings.Count(said, "“") != 2 || !strings.Contains(said, "hours.txt”") || !strings.Contains(said, "still has this folder open") {
		t.Errorf("%q %v", said, err)
	}
	if all, _ := b.Branches(ctx); len(all) != 0 {
		t.Errorf("%+v", all)
	}
	b.OlderOpen(false)
	if said, _ := b.BranchesHeld(ctx); said != "" {
		t.Errorf("%q", said)
	}
}

// While an older Marshal is open its branches are not offered; the others are.
func TestOlderOpenKeepsItsBranches(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.older("marshal/RUN-1/half", "trunk", "half.txt")
	b.older("mine/own", "trunk", "own.txt")
	b.TakeEarlier(ctx, Earlier{Held: true})
	if all, err := b.Branches(ctx); err != nil || len(all) != 1 || all[0].Name != "mine/own" {
		t.Errorf("%+v %v", all, err)
	}
	if _, err := b.Bring(ctx, "marshal/RUN-1/half"); err == nil || !strings.Contains(err.Error(), "older Marshal still has") {
		t.Error(err)
	}
	b.OlderOpen(false)
	if _, err := b.Bring(ctx, "marshal/RUN-1/half"); err != nil {
		t.Error(err)
	}
}

// What an earlier Marshal left is told once, and what is new is still told.
func TestEarlierIsToldOnce(t *testing.T) {
	b := newBench(t)
	tell := func(want int, branches ...string) {
		t.Helper()
		var runs []EarlierRun
		for _, branch := range branches {
			runs = append(runs, EarlierRun{ID: branch, Branches: []string{branch}})
		}
		if a := b.next().TakeEarlier(context.Background(), Earlier{Mode: "auto", Auto: runs}); len(a.Notes) != want || slices.Contains(a.Notes, "") {
			t.Errorf("%q, not %d notes", a.Notes, want)
		}
	}
	tell(2, "old/one")
	tell(0, "old/one")
	tell(1, "old/one", "old/two")
	tell(0, "old/one", "old/two")
}

// The tasks that were taken over are told of as long as one of them is not built.
func TestOlderTasksAreBuilt(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	if said, err := b.EarlierTasks(); said != "" || err != nil {
		t.Errorf("%q %v", said, err)
	}
	a := b.TakeEarlier(ctx, Earlier{Tasks: []EarlierTask{{ID: "p/a", Title: "First"}, {ID: "p/b", Title: "Second"}}})
	if said, err := b.EarlierTasks(); err != nil || !slices.Equal(a.Notes, []string{said}) || !slices.Equal(a.Marks, []EarlierMark{{Tasks: true}}) {
		t.Errorf("%q %v, but %+v", said, err, a)
	}
	b.AddTask(Task{Title: "Mine"}) // is not counted
	tasks, _ := b.Tasks()
	b.read(b.Build(ctx, BuildOrder{Task: tasks[0], Engine: EngineChoice{Engine: "played"}}))
	if said, _ := b.EarlierTasks(); !strings.HasPrefix(said, "One task ") {
		t.Errorf("%q", said)
	}
	b.DropTask(tasks[1].ID)
	if said, err := b.EarlierTasks(); said != "" || err != nil {
		t.Errorf("%q %v", said, err)
	}
}

// Tasks that could not be taken over are marked, and the next start takes them.
func TestOlderTasksAreTriedAgain(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	e, save := Earlier{Tasks: []EarlierTask{{ID: "p/a", Title: "First"}}}, b.needs.Store.Save
	b.needs.Store.Save = func(r Record) error {
		if r.Kind == planKind {
			return errors.New("full")
		}
		return save(r)
	}
	if a := b.next().TakeEarlier(ctx, e); !slices.Equal(a.Marks, []EarlierMark{{Again: true}}) || !strings.HasSuffix(a.Notes[0], "tries it again.") {
		t.Errorf("%+v", a)
	}
	b.needs.Store.Save = save
	if a := b.next().TakeEarlier(ctx, e); !slices.Equal(a.Marks, []EarlierMark{{Tasks: true}}) {
		t.Errorf("%+v", a)
	}
}
