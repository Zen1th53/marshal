package work

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

func TestReviewNeedsThePendingDecision(t *testing.T) {
	a := approval{"review", "tip"}
	k := kept{ReviewID: "review", Run: Run{State: RunFinished}}
	if err := a.check(k); err != nil {
		t.Fatal(err)
	}
	k.State = RunDeclined
	if a.check(k) == nil {
		t.Fatal("declined")
	}
	k.State, k.Newer = RunFinished, "replacement"
	if a.check(k) == nil {
		t.Fatal("superseded")
	}
	k.Newer, k.ReviewID = "", "another"
	if a.check(k) == nil {
		t.Fatal("another review")
	}
}

func TestDeclineReadsUnderLockAndAcceptIsIdempotent(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	k := kept{Run: Run{ID: "run", State: RunAccepted, Branch: "topic", Into: "main"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	load := h.needs.Store.Load
	h.needs.Store.Load = func(kind, key string) (Record, bool, error) {
		if kind == runKind && h.folders.TryLock() {
			h.folders.Unlock()
			t.Fatal("decision read before acquiring the folder lock")
		}
		return load(kind, key)
	}
	if _, err := h.Decline(t.Context(), k.ID); err == nil {
		t.Fatal("declined accepted work")
	}
	h.needs.Store.Load = load // Accept also reads before the lock, to compile without it, and again under it
	if d, err := h.Accept(t.Context(), k.ID); err != nil || d.Into != "main" || d.Branch != "topic" {
		t.Fatal(d, err)
	}
}

func TestPendingDeliverySurvivesSourceRemoval(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	k := kept{PendingInto: "main", PendingSource: "checked", Run: Run{ID: "run", State: RunFinished, Branch: "gone"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch strings.Join(a, " ") {
		case "rev-parse --verify --quiet refs/heads/main^{commit}":
			return "newer", "", 0
		case "merge-base --is-ancestor checked newer":
			return "", "", 0
		}
		t.Fatal(a)
		return "", "", 1
	}
	if why, never := h.beforeRun(k.ID); why != "" || never != "" {
		t.Fatal(why, never)
	}
	saved, err := h.load(k.ID)
	if err != nil || saved.State != RunAccepted || saved.PendingSource != "" || saved.Into != "main" {
		t.Fatal(saved, err)
	}
}

func TestCleanupDeletesOnlyTheCheckedCommit(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	k := kept{Run: Run{ID: "run", State: RunAccepted, Branch: "worker", Into: "main"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	source, attempt := "old", ""
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			if strings.Contains(a[3], "main") {
				return "main", "", 0
			}
			return source, "", 0
		case "merge-base":
			source = "new"
		case "for-each-ref":
		case "update-ref":
			attempt = a[len(a)-1]
			if attempt != source {
				return "", "", 1
			}
		default:
			t.Fatal(a)
		}
		return "", "", 0
	}
	done, err := h.RemoveLeftovers(t.Context(), []string{k.ID}, true, false)
	if err != nil || done.Branches != 0 || len(done.Kept) != 1 || attempt != "old" {
		t.Fatal(done, attempt, err)
	}
}

func TestComparisonFailureStopsAutomaticMerge(t *testing.T) {
	h := New()
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		if a[0] == "merge-base" {
			return "", "", 0
		}
		return "", "Too large", -1
	}
	k := kept{Since: "base", Met: "ours", Run: Run{Commit: "worker", State: RunFinished}}
	k.Dropped, k.ComparisonFailed = h.missing(t.Context(), k)
	if err := (approval{tip: "worker"}).check(k); err == nil || err.Error() != incomplete {
		t.Fatal(err)
	}
}

func TestRetryLastSaveWithReport(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	k := kept{Run: Run{ID: "run", State: Running, Branch: "worker"}}
	j := &job{id: k.ID}
	h.jobs[k.ID] = j
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	save := h.needs.Store.Save
	h.needs.Store.Save = func(r Record) error {
		if r.Kind == runKind {
			return errors.New("full")
		}
		return save(r)
	}
	k.Report = "finished report"
	if e := h.endRun(k, Event{Kind: Finished}); e.Kind != Failed {
		t.Fatal(e)
	}
	j.ended = true
	h.needs.Store.Save = save
	if _, err := h.ended(k.ID); err != nil {
		t.Fatal(err)
	}
	saved, err := h.load(k.ID)
	if err != nil || saved.State != RunFinished || saved.Report != k.Report {
		t.Fatal(saved, err)
	}
}

func TestPartialWorkerCreationHasAnAddress(t *testing.T) {
	h := New()
	h.Connect(Needs{WorkersFolder: t.TempDir(), Store: memory()})
	k := kept{Top: "project", Run: Run{ID: "run", State: Running}}
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		if a[0] == "show-ref" {
			return "", "", 1
		}
		if a[0] != "worktree" {
			t.Fatal(a)
		}
		saved, err := h.load(k.ID)
		if err != nil || saved.Path != a[4] || saved.Branch != a[3] {
			t.Fatal(saved, err, a)
		}
		if err := os.Mkdir(saved.Path, 0700); err != nil {
			t.Fatal(err)
		}
		return "", "interrupted", 1
	}
	if _, err := h.createFolder(t.Context(), &k, workers.Place{Top: k.Top}); err == nil || k.Path == "" || k.Branch == "" {
		t.Fatal(k, err)
	}
}

func TestStaleTaskEditor(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	if _, err := h.AddTask(Task{Title: "A"}); err != nil {
		t.Fatal(err)
	}
	text, revision, err := h.TasksText()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.AddTask(Task{Title: "B"}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.SaveTasksText(text, revision); err == nil {
		t.Fatal("stale save succeeded")
	}
	if tasks, err := h.Tasks(); err != nil || len(tasks) != 2 || tasks[1].Title != "B" {
		t.Fatal(tasks, err)
	}
}

func TestOneClickChoosesWorkerAndMode(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	j := &job{id: "job", ctx: t.Context(), grown: make(chan struct{}), with: EngineChoice{Engine: "first"}, about: about{account: "first account"}}
	h.jobs[j.id] = j
	asked := j.grown
	done := make(chan bool, 1)
	go func() { yes, _ := h.askFirst(t.Context(), j, BuildOrder{}, false, ""); done <- yes }()
	<-asked
	engine, mode := EngineChoice{Engine: "second", Model: "fast"}, Mode{ID: "read"}
	if h.AnswerWith(j.id, "stale", "yes", engine, mode) == nil {
		t.Fatal("stale click")
	}
	if err := h.AnswerWith(j.id, "start-job", "yes", engine, mode); err != nil {
		t.Fatal(err)
	}
	if !<-done || j.with != engine || j.terms.Mode != mode || j.account != "" {
		t.Fatal(j.with, j.terms.Mode)
	}
	if h.AnswerWith(j.id, "start-job", "yes", engine, mode) == nil {
		t.Fatal("second click")
	}
}

func TestChangedDestinationAllowsDecline(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	k := kept{Run: Run{ID: "run", Branch: "worker", State: RunFinished}, PendingSource: "source", PendingInto: "main", Checkout: deliver.Checkout{Folder: "project", Base: "base", Result: "result"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		if a[0] == "rev-parse" {
			return "later", "", 0
		}
		if a[0] == "merge-base" {
			return "", "", 1
		}
		t.Fatal(a)
		return "", "", 1
	}
	runs, err := h.SavedRuns()
	if err != nil || !strings.Contains(runs[0].Why, "interrupted merge") {
		t.Fatal(runs, err)
	}
	if _, _, err := h.Decide(t.Context(), k.ID, runs[0].Decision, false, "", nil); err != nil {
		t.Fatal(err)
	}
}
