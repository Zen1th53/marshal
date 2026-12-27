//go:build unix

package work

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/tools"
)

const secret = "violet-heron"

// forgetful is a project in which everything written before a moment may reach no engine.
type forgetful struct {
	*Head
	t      *testing.T
	since  time.Time
	sent   []string
	branch string
	all    atomic.Bool // nothing is forgotten yet
}

// olderWork starts with work that was ordered, built, reviewed and tested before the user
// forgot something, and with whose words every place is filled.
func olderWork(t *testing.T) *forgetful {
	n := shop(t)
	put(t, n.Folder, "src/main.go", "package main")
	f := &forgetful{t: t, since: now().Add(-time.Hour), branch: "marshal/" + secret}
	n.MayTell = func(said time.Time, _ ...string) bool { return f.all.Load() || said.After(f.since) }
	n.Engines = func() []Named { return []Named{{"test", "Test"}} }
	open := func(context.Context, Opening) (Session, error) { return "session", nil }
	n.OpenWorker = func(ctx context.Context, o Opening, _ TreeHead) (Session, error) { return open(ctx, o) }
	n.Engine = Engine{OpenFor: open, Close: func(Session) {}, Cancel: func(Session) error { return nil },
		Send: func(_ context.Context, _ Session, m Message) <-chan Event {
			f.sent = append(f.sent, m.Text)
			ch := make(chan Event, 2)
			ch <- Event{Kind: TextPiece, Text: "No findings."}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		}}
	f.Head = connected(n)
	t.Cleanup(f.Close)
	made, current := map[string]bool{f.branch: true}, f.branch
	fake := workerGit(t, n.Folder, &current)
	f.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		if a[0] == "worktree" && a[1] == "add" && len(a) > 3 {
			made[a[3]] = true
		}
		if a[0] == "rev-parse" && made[strings.TrimSuffix(strings.TrimPrefix(a[len(a)-1], "refs/heads/"), "^{commit}")] {
			return "worker", "", 0
		}
		if a[0] == "diff" && strings.Contains(strings.Join(a, " "), "--name") {
			return "src/orders/pay.go\x00", "", 0
		}
		if a[0] == "write-tree" { // what the engine was told is enough here
			return "", "", 1
		}
		return fake(ctx, dir, a...)
	}
	before := f.since.Add(-time.Hour)
	scope, _ := n.Resolve(t.Context(), Task{Head: "orders"})
	k := kept{Top: n.Folder, Owner: "old", Scope: scope, Choice: EngineChoice{Engine: "test"}, Said: before, Began: before, ReviewSaid: before,
		Language: language.Of("Zeig " + secret),
		Run: Run{ID: "old", Task: Task{Head: "orders", Reference: "selection", Title: "Add " + secret, Do: "Write \"" + secret + "\" at 3.50 in pay.go", Done: secret + " is there"},
			State: RunStopped, Started: before, Ended: before, Branch: f.branch, Into: "main", Commit: "worker", Base: "base", Files: 1,
			Report: "I wrote " + secret, Why: "It met " + secret, Note: "Mind " + secret, Follow: "The review did not start: " + secret,
			Review: &Review{At: before, Findings: []Finding{{Place: "pay.go:3", Wrong: secret + " is missing", Serious: "high"}}},
			Check:  &Check{At: before, State: CheckFailed, Command: "make test", Output: secret}}}
	if err := f.save(k); err != nil {
		t.Fatal(err)
	}
	f.note("old", about{what: "build", run: "old", title: k.Task.Title}, "failed: "+secret)
	f.note("plan", about{what: "plan", title: secret}, "finished")
	return f
}

func (f *forgetful) clean(what, text string) {
	f.t.Helper()
	if strings.Contains(text, secret) {
		f.t.Errorf("%s: %s", what, text)
	}
}

// An engine that looks at older work learns how it stands and none of its words.
func TestForgottenWordsStayOutOfTheStatus(t *testing.T) {
	f := olderWork(t)
	if err := f.storeTasks([]Task{{ID: "t1", Title: "Task " + secret, Do: secret}}); err != nil {
		t.Fatal(err)
	}
	if err := f.saveJSON(planKind, goalKey, Goal{Design: secret, Review: &Review{Findings: []Finding{{Place: secret, Wrong: secret}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AddTask(Task{Title: "Brand new"}); err != nil {
		t.Fatal(err)
	}
	call := func(name string, args map[string]string) string {
		t.Helper()
		c := tools.Call{}
		for k, v := range args {
			c[k], _ = json.Marshal(v)
		}
		for _, one := range f.tools() {
			if one.Name == name {
				text, err := one.Run(t.Context(), c)
				if err != nil {
					text = err.Error()
				}
				return text
			}
		}
		t.Fatal(name)
		return ""
	}
	// A new order waits for a task of before.
	if err := f.save(kept{Said: now(), Began: now(), Run: Run{ID: "new", Task: Task{Title: "Newer"}, State: RunStopped, Why: "Waits until the work on “Task " + secret + "” is merged."}}); err != nil {
		t.Fatal(err)
	}
	whole, err := f.Digest()
	if err != nil {
		t.Fatal(err)
	}
	f.clean("digest", whole)
	for _, want := range []string{"run old", "stopped, its work is kept", "Brand new", "pay.go:3", "words are left out"} {
		if !strings.Contains(whole, want) {
			t.Errorf("%q is not in %s", want, whole)
		}
	}
	for _, only := range []string{"", "waiting", "tasks", "work", "events", "engines"} {
		f.clean("status "+only, call("work_status", map[string]string{"only": only}))
	}
	if got := call("work_result", map[string]string{"run": "old"}); !strings.Contains(got, "make test") {
		t.Error(got)
	} else {
		f.clean("result", got)
	}
	for _, id := range []string{"old", "plan"} {
		f.clean("receipt", call("work_receipt", map[string]string{"id": id}))
	}
	f.clean("merge", call("work_merge", map[string]string{"run": "old"}))
	f.clean("wait", call("work_wait", nil))
	runs, err := f.SavedRuns()
	if err != nil || !strings.Contains(runs[0].Task.Title, secret) || !strings.Contains(runs[0].Report, secret) {
		t.Error("the user does not see the work any more", err)
	}
}

// Going on with older work, reviewing it and connecting it need none of its words.
func TestForgottenWordsReachNoWorkerOrReviewer(t *testing.T) {
	last := func(t *testing.T, f *forgetful, events <-chan Event) (e Event, steps string) {
		t.Helper()
		for e = range events {
			steps += e.Activity.Title + "\n"
		}
		if e.Kind != Finished || len(f.sent) == 0 {
			t.Fatal(e.Text, len(f.sent))
		}
		for _, text := range f.sent {
			f.clean("sent", text)
		}
		return e, steps
	}
	t.Run("go on", func(t *testing.T) {
		f := olderWork(t)
		e, steps := last(t, f, f.Rework(t.Context(), ReworkOrder{Run: "old", Note: "Round it up", Findings: true}))
		if !strings.Contains(f.sent[0], "Round it up") || !strings.Contains(f.sent[0], "pay.go:3") || !strings.Contains(steps, "not told the earlier order") {
			t.Error(steps, f.sent[0])
		}
		// The next one still has the old order, and its age.
		next, err := f.load(e.Job)
		if err != nil || !next.Said.Equal(f.since.Add(-time.Hour)) || !strings.Contains(next.Task.Title, secret) {
			t.Fatal(next.Said, err)
		}
		f.clean("branch", next.Branch)
		digest, _ := f.Digest()
		f.clean("digest", digest)
		last(t, f, f.Rework(t.Context(), ReworkOrder{Run: e.Job}))
	})
	t.Run("review", func(t *testing.T) {
		f := olderWork(t)
		if err := f.change("old", func(k *kept) { k.TaskFiles = []string{"src/main.go"} }); err != nil {
			t.Fatal(err)
		}
		if _, steps := last(t, f, f.Review(t.Context(), ReviewOrder{Run: "old", Engine: EngineChoice{Engine: "test"}})); !strings.Contains(steps, "not told the order") {
			t.Error(steps)
		}
		if strings.Contains(f.sent[0], "3.50") || !strings.Contains(f.sent[0], "Ordered files: src/main.go") {
			t.Error(f.sent[0])
		}
	})
	t.Run("connect", func(t *testing.T) {
		f := olderWork(t)
		if err := f.change("old", func(k *kept) {
			k.State, k.Join = RunFinished, []string{"src/main.go call " + secret, "src/node.json add " + secret}
		}); err != nil {
			t.Fatal(err)
		}
		k, _ := f.load("old")
		for range f.JoinTreeAt(t.Context(), "old", k.decision()) {
		}
		if len(f.sent) != 1 || !strings.Contains(f.sent[0], "src/main.go use orders") || !strings.Contains(f.sent[0], "src/node.json list orders as a child") {
			t.Fatal(f.sent)
		}
		f.clean("connect", f.sent[0])
	})
}

// An order of which nothing is made yet cannot go on without its words. The user is told
// what to do instead, and a new order goes through.
func TestForgottenOrderIsAskedAnew(t *testing.T) {
	f := olderWork(t)
	if err := f.change("old", func(k *kept) { k.Branch, k.Commit = "", "" }); err != nil {
		t.Fatal(err)
	}
	var e Event
	for e = range f.Rework(t.Context(), ReworkOrder{Run: "old"}) {
	}
	if e.Kind != Failed || !strings.Contains(e.Text, "in your own words") || len(f.sent) > 0 {
		t.Fatal(e, f.sent)
	}
	for e = range f.Build(t.Context(), BuildOrder{Task: Task{Head: "orders", Title: "Fresh"}, Engine: EngineChoice{Engine: "test"}}) {
	}
	if e.Kind != Finished || len(f.sent) != 1 || !strings.Contains(f.sent[0], "The task: Fresh") {
		t.Fatal(e.Text, f.sent)
	}
}

// A memory that is forgotten while a worker waits for its turn counts too.
func TestForgottenDuringTheWait(t *testing.T) {
	f := olderWork(t)
	f.all.Store(true)
	events := f.Rework(t.Context(), ReworkOrder{Run: "old", Findings: true, NotBefore: time.Now().Add(200 * time.Millisecond)})
	f.all.Store(false)
	for range events {
	}
	if len(f.sent) != 1 {
		t.Fatal(f.sent)
	}
	f.clean("sent", f.sent[0])
}
