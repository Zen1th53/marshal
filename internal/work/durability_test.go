//go:build unix

package work

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/leftover"
)

func connected(n Needs) *Head {
	h := New()
	h.runTests = compiles // no test starts a real compiler
	h.Connect(n)
	return h
}

func TestSimultaneousEditorsAndDecisions(t *testing.T) {
	n := Needs{Store: memory(), Folder: t.TempDir(), WorkersFolder: t.TempDir()}
	a, b := connected(n), connected(n)
	_, v, err := a.TasksText()
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	replies := make(chan error, 2)
	for i, h := range []*Head{a, b} {
		go func() { <-start; _, err := h.SaveTasksText(fmt.Sprint(i), v); replies <- err }()
	}
	close(start)
	if first, second := <-replies, <-replies; (first == nil) == (second == nil) {
		t.Fatal(first, second)
	}
	k := kept{Run: Run{ID: "work", Branch: "worker", State: RunFinished}}
	if err := a.save(k); err != nil {
		t.Fatal(err)
	}
	for range 15 {
		go func() { replies <- a.change(k.ID, func(now *kept) { now.Report += "A" }) }()
		go func() { replies <- b.change(k.ID, func(now *kept) { now.Report += "B" }) }()
		for range 2 {
			if err := <-replies; err != nil {
				t.Fatal(err)
			}
		}
	}
	if saved, err := a.load(k.ID); err != nil || len(saved.Report) != 30 {
		t.Fatal(saved.Report, err)
	}
	if _, err := a.Decline(t.Context(), k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Decline(t.Context(), k.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.register(kept{Run: Run{ID: "late", From: k.ID, State: Running}}, &k); err == nil {
		t.Fatal("stale rework")
	}
}

func TestDamageStopsUpdates(t *testing.T) {
	for _, r := range []Record{
		{Kind: planKind, Key: planKey, Data: []byte("null")},
		{Kind: planKind, Key: planKey, Data: []byte("[{}]")},
		{Kind: planKind, Key: besideKey, Data: []byte("null")},
		{Kind: planKind, Key: goalKey, Data: []byte("null")},
		{Kind: runKind, Key: "x", Data: []byte("{")},
		{Kind: runKind, Key: "x", Data: []byte(`{"ID":"another","State":"finished"}`)},
	} {
		n := Needs{Store: memory()}
		h := connected(n)
		task, err := h.AddTask(Task{Title: "Work"})
		if err != nil {
			t.Fatal(err)
		}
		n.Store.Save(r)
		h = connected(n)
		switch r.Key {
		case planKey:
			_, err = h.AddTask(Task{Title: "Next"})
		case goalKey:
			err = h.SaveNotes("Next", "")
		case besideKey:
			if h.before(task.ID) == "" {
				t.Fatal("lost prerequisites")
			}
			err = h.Arrange(task.ID, nil, nil)
		default:
			if _, err = h.SavedRuns(); err == nil {
				t.Fatal("hidden damage")
			}
			_, err = h.Decline(t.Context(), r.Key)
		}
		got, _, _ := n.Store.Load(r.Kind, r.Key)
		if err == nil || strings.ContainsAny(err.Error(), "{}\n") || !slices.Equal(got.Data, r.Data) {
			t.Fatal(r.Key, err)
		}
	}
}

func TestRefusedSavesAcrossRestarts(t *testing.T) {
	for cut := 1; cut <= 3; cut++ {
		n := Needs{Store: memory()}
		h := connected(n)
		original, err := h.AddTask(Task{Title: "Old"})
		if err != nil {
			t.Fatal(err)
		}
		save := n.Store.Save
		writes := 0
		h.needs.Store.Save = func(r Record) error {
			writes++
			if writes >= cut {
				return os.ErrPermission
			}
			return save(r)
		}
		err = h.addTasks([]Task{{Title: "New"}}, language.Of("Salom"))
		list, readErr := connected(n).Tasks()
		if readErr != nil || len(list) == 0 || list[0] != original || (len(list) == 2) != (err == nil) || (err != nil && strings.Contains(err.Error(), "permission")) {
			t.Fatal(cut, list, err, readErr)
		}
	}
	n := Needs{Store: memory()}
	h := connected(n)
	k := kept{Run: Run{ID: "work", Branch: "worker", State: RunFinished}, Path: t.TempDir()}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	h.needs.Store.Save = func(Record) error { return os.ErrPermission }
	h.workers.Git = func(context.Context, string, ...string) (string, string, int) {
		t.Fatal("cleanup before save")
		return "", "", 1
	}
	if _, err := h.Decline(t.Context(), k.ID); err == nil || !strings.Contains(err.Error(), "left in place") {
		t.Fatal(err)
	}
	if saved, err := connected(n).load(k.ID); err != nil || saved.State != RunFinished {
		t.Fatal(saved, err)
	}
}

func TestTaskTextAndCompletion(t *testing.T) {
	n := Needs{Store: memory()}
	h := connected(n)
	task, err := h.AddTask(Task{Title: "O‘zbekcha Ўзбекча Русский 😀", Do: "Matn\x00\x1b[31m\nTask: literal\nDone: inside\n\\Task: literal", Done: "Тайёр"})
	if err != nil {
		t.Fatal(err)
	}
	text, v, err := h.TasksText()
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := connected(n).SaveTasksText(text, v)
	if err != nil || len(tasks) != 1 || tasks[0] != task {
		t.Fatal(tasks, err)
	}
	if err := h.save(kept{Run: Run{ID: "run", State: RunAccepted, Task: task}}); err != nil {
		t.Fatal(err)
	}
	task.Title = "Другой"
	if err := h.ChangeTask(task); err != nil {
		t.Fatal(err)
	}
	if list, err := h.TaskList(); err != nil || list[0].State != TaskOpen {
		t.Fatal(list, err)
	}
}

func TestLargePlanAndFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("large plan and worker folder")
	}
	start := time.Now()
	h := connected(Needs{Store: memory()})
	_, revision, _ := h.TasksText()
	text := strings.Repeat("Task: Salom 😀\nDo: Текшириш\nDone: Готово\n", 5000) + strings.Repeat("Давом\n", 100000)
	tasks, err := h.SaveTasksText(text, revision)
	if err != nil || len(tasks) != 5000 {
		t.Fatal(len(tasks), err)
	}
	if list, err := h.TaskList(); err != nil || len(list) != 5000 {
		t.Fatal(len(list), err)
	}
	t.Logf("plan %d bytes, save and list %d tasks in %v", len(text), len(tasks), time.Since(start))
	dir := t.TempDir()
	start = time.Now()
	for i := range 5000 {
		put(t, dir, fmt.Sprint(i), "12345678")
	}
	t.Log("write 5000 files", time.Since(start))
	start = time.Now()
	if size := leftover.Size(t.Context(), dir); size != 40000 {
		t.Fatal(size)
	}
	t.Log("measure 5000 files", time.Since(start))
}

func TestOldDecisionsAndMovedReview(t *testing.T) {
	h := connected(Needs{Store: memory()})
	old := kept{Run: Run{ID: "old", State: RunFinished, Branch: "topic", Review: &Review{}}, ReviewTip: "reviewed"}
	if err := h.save(old); err != nil {
		t.Fatal(err)
	}
	h.workers.Git = func(context.Context, string, ...string) (string, string, int) { return "later", "", 0 }
	if _, err := h.Accept(t.Context(), old.ID); !errors.Is(err, deliver.SourceChanged) {
		t.Fatal(err)
	}
	next := kept{Run: Run{ID: "new", From: old.ID, Branch: "replacement", State: RunFinished}}
	if err := h.save(next); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Accept(t.Context(), old.ID); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatal(err)
	}
	if _, err := h.Decline(t.Context(), old.ID); err == nil {
		t.Fatal("old decline")
	}
	old.Branch, old.From, old.State = "", next.ID, RunStopped
	next.Branch, next.State = "", RunStopped
	if h.save(old) != nil || h.save(next) != nil {
		t.Fatal("save")
	}
	if _, err := h.newRework(t.Context(), ReworkOrder{Run: old.ID}, false); err == nil {
		t.Fatal("cyclic history")
	}
}

func TestRestartAtCheckoutBoundaries(t *testing.T) {
	for _, stage := range []string{"intent", "checkout", "ref", "edited", "disk full", "wrong branch"} {
		t.Run(stage, func(t *testing.T) {
			n := Needs{Store: memory(), Folder: t.TempDir(), WorkersFolder: t.TempDir()}
			k := kept{Run: Run{ID: "run", State: RunFinished, Branch: "worker"}, PendingInto: "main", PendingSource: "source", Checkout: deliver.Checkout{Folder: n.Folder, Base: "base", Result: "result"}}
			if err := connected(n).save(k); err != nil {
				t.Fatal(err)
			}
			tip, index := "base", "result"
			if stage == "ref" {
				tip = "result"
			}
			if stage == "intent" {
				index = "base"
			}
			if stage == "edited" {
				index = "mine"
			}
			writes := 0
			git := func(_ context.Context, _ string, a ...string) (string, string, int) {
				switch a[0] {
				case "rev-parse":
					return tip, "", 0
				case "merge-base":
					if a[3] == "base" {
						return "", "", 1
					}
				case "symbolic-ref":
					if stage == "wrong branch" {
						return "refs/heads/other", "", 0
					}
					return "refs/heads/main", "", 0
				case "diff-tree":
					return "Ўзбекча\n😀\x00", "", 0
				case "--literal-pathspecs":
					if a[1] == "status" {
						return "", "", 0
					}
					if a[5] != index {
						return "", "", 1
					}
				case "update-ref":
					if a[3] != "refs/heads/main" || a[4] != "result" || a[5] != tip {
						t.Fatal(a)
					}
					writes++
					tip = a[4]
				default:
					t.Fatal(a)
				}
				return "", "", 0
			}
			for restart := range 2 {
				h := connected(n)
				h.workers.Git = git
				if stage == "disk full" && restart == 0 {
					h.needs.Store.Save = func(Record) error { return os.ErrPermission }
				}
				saved, err := h.ended(k.ID)
				if stage == "wrong branch" || stage == "edited" || stage == "disk full" && restart == 0 {
					if err == nil {
						t.Fatal("unsafe recovery", saved)
					}
					continue
				}
				if err != nil || (saved.State == RunAccepted) != (stage != "intent") || saved.PendingSource != "" {
					t.Fatal(saved, err)
				}
			}
			if want := stage == "checkout" || stage == "disk full"; writes > 1 || (writes == 1) != want {
				t.Fatal(writes)
			}
		})
	}
}

func TestLostRepairRetainsUnmergedPathsBeforeStaging(t *testing.T) {
	h := connected(Needs{Store: memory()})
	k := kept{Run: Run{ID: "repair", State: Running, Branch: "worker"}, Path: t.TempDir(), AskSolve: true}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	h.needs.Store.Save = func(Record) error { return os.ErrPermission }
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "symbolic-ref":
			return "refs/heads/worker", "", 0
		case "diff":
			return "conflict\x00", "", 0
		default:
			t.Fatal("staging before save", a)
		}
		return "", "", 1
	}
	if _, err := h.ended(k.ID); err == nil || !strings.Contains(err.Error(), "saved") {
		t.Fatal(err)
	}
}

func TestCleanupAfterLateCommit(t *testing.T) {
	h := connected(Needs{Store: memory()})
	k := kept{Run: Run{ID: "run", State: RunDeclined, Branch: "worker", Into: "main", Commit: "seen"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			return "later", "", 0
		case "merge-base":
			return "", "", 1
		default:
			t.Fatal(a)
		}
		return "", "", 1
	}
	done, err := h.RemoveLeftovers(t.Context(), []string{k.ID}, true, true)
	if err != nil || done.Branches != 0 || len(done.Kept) != 1 {
		t.Fatal(done, err)
	}
}

func TestDamagedRunAtWorkerEnd(t *testing.T) {
	h := connected(Needs{Store: memory()})
	h.needs.Store.Save(Record{Kind: runKind, Key: "job", Data: []byte("{")})
	last := h.endRun(kept{Run: Run{ID: "job", State: Running}}, Event{Kind: Finished})
	r, _, _ := h.needs.Store.Load(runKind, "job")
	if last.Kind != Failed || string(r.Data) != "{" {
		t.Fatal(last)
	}
}

func TestOldAcceptCannotReverseNewDecline(t *testing.T) {
	n := Needs{Store: memory(), Folder: t.TempDir(), WorkersFolder: t.TempDir()}
	a, b := connected(n), connected(n)
	k := kept{Run: Run{ID: "job", State: RunFinished, Branch: "worker", Commit: "original"}}
	if err := a.save(k); err != nil {
		t.Fatal(err)
	}
	list, err := a.SavedRuns()
	if err != nil || len(list) != 1 || list[0].Decision == "" {
		t.Fatal(list, err)
	}
	click := list[0].Decision
	if _, _, err := b.Decide(t.Context(), k.ID, click, false, "", nil); err != nil {
		t.Fatal(err)
	}
	for _, accept := range []bool{true, false} {
		if _, _, err := a.Decide(t.Context(), k.ID, click, accept, "", nil); !errors.Is(err, staleDecision) {
			t.Fatal(err)
		}
	}
	if saved, err := connected(n).load(k.ID); err != nil || saved.State != RunDeclined {
		t.Fatal(saved, err)
	}
}

func TestCloseWaitsForDecision(t *testing.T) {
	n := Needs{Store: memory()}
	h := connected(n)
	k := kept{Run: Run{ID: "job", Branch: "worker", State: RunFinished}, LocalBranch: "saved-copy"}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	list, err := connected(n).SavedRuns()
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Why, "saved-copy") {
		t.Fatal(list, err)
	}
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.needs.Store.Save = func(r Record) error {
		if r.Kind == runKind {
			close(entered)
			<-release
		}
		return n.Store.Save(r)
	}
	result := make(chan error, 1)
	go func() { _, err := h.Decline(t.Context(), k.ID); result <- err }()
	<-entered
	go func() { h.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("closed before decision saved")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	<-closed
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if _, err := h.Decline(t.Context(), k.ID); err == nil {
		t.Fatal("decision after close")
	}
}

func TestEveryTruncatedRecordStaysIntact(t *testing.T) {
	n := Needs{Store: memory()}
	h := connected(n)
	task, err := h.AddTask(Task{Title: "Ўзбекча 😀", Do: "Salom"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Arrange(task.ID, nil, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := h.SaveNotes("Always", "Design"); err != nil {
		t.Fatal(err)
	}
	k := kept{Run: Run{ID: "job", Task: task, State: RunFinished, Branch: "worker", Review: &Review{}}, ReviewTip: "reviewed", PendingSource: "reviewed", PendingInto: "main", Checkout: deliver.Checkout{Folder: "folder", Base: "base", Result: "combined"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{runKind, planKind} {
		records, _ := n.Store.List(kind)
		for _, whole := range records {
			for cut := range len(whole.Data) {
				r := whole
				r.Data = r.Data[:cut]
				n.Store.Save(r)
				next := connected(n)
				next.workers.Git = func(context.Context, string, ...string) (string, string, int) {
					t.Fatal("Git on damaged record")
					return "", "", 1
				}
				switch r.Key {
				case "job":
					err = next.change(k.ID, func(k *kept) { k.State = RunDeclined })
				case planKey:
					err = next.DropTask(task.ID)
				case besideKey:
					err = next.Arrange(task.ID, nil, nil)
				case goalKey:
					err = next.ForgetGoal()
				default:
					t.Fatal(r.Key)
				}
				got, _, _ := n.Store.Load(r.Kind, r.Key)
				if err == nil || !slices.Equal(got.Data, r.Data) {
					t.Fatal(r.Key, cut, err)
				}
			}
			t.Log(whole.Key, len(whole.Data), "cuts")
			n.Store.Save(whole)
		}
	}
}

func TestInterruptedFiles(t *testing.T) {
	for _, content := range []string{"worker", "later edit", "added"} {
		t.Run(content, func(t *testing.T) {
			n := Needs{Store: memory(), Folder: t.TempDir(), WorkersFolder: t.TempDir()}
			put(t, n.Folder, "file", content)
			h := connected(n)
			k := kept{Run: Run{ID: "run", State: RunFinished, Branch: "worker"}, PendingInto: "main", PendingSource: "source", Checkout: deliver.Checkout{Folder: n.Folder, Base: "base", Result: "result"}}
			if err := h.save(k); err != nil {
				t.Fatal(err)
			}
			h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
				switch a[0] {
				case "rev-parse":
					return "base", "", 0
				case "symbolic-ref":
					return "refs/heads/main", "", 0
				case "merge-base":
					if a[3] == "base" {
						return "", "", 1
					}
				case "diff-tree":
					return "file\x00", "", 0
				case "hash-object":
					if content != "later edit" {
						return "worker-id", "", 0
					}
					return "edit-id", "", 0
				case "--literal-pathspecs":
					switch a[1] {
					case "status":
						if content == "added" {
							return "?? file\x00", "", 0
						}
						return " M file\x00", "", 0
					case "diff":
					case "ls-tree":
						if a[3] == "base" {
							if content == "added" {
								return "", "", 0
							}
							return "100644 blob base-id\tfile\x00", "", 0
						}
						return "100644 blob worker-id\tfile\x00", "", 0
					case "restore":
						if content == "added" {
							return "", "", 1
						}
						put(t, n.Folder, "file", "base")
					default:
						t.Fatal(a)
					}
				default:
					t.Fatal(a)
				}
				return "", "", 0
			}
			runs, err := h.SavedRuns()
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(n.Folder + "/file")
			if content == "added" {
				if !os.IsNotExist(err) {
					t.Fatal("added file remains")
				}
				return
			}
			if content == "worker" {
				if err != nil || string(data) != "base" {
					t.Fatal("interrupted files remain", string(data), err)
				}
			} else if err != nil || string(data) != content || !strings.Contains(runs[0].Why, "interrupted merge") {
				t.Fatal("later edit lost or unexplained", string(data), runs[0].Why)
			}
		})
	}
}
