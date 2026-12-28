//go:build unix

package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
)

// Both workers start before either connection. The root is one line, so
// a second edit based on the original line would conflict with the first.
func TestTwoConnectionsToOneRoot(t *testing.T) {
	n := shop(t)
	ready := make(chan struct{}, 2)
	n.Happened = func(e Happening) {
		if e.What == "join" && e.Run == "orders" && e.Text == "finished" {
			ready <- struct{}{}
		}
	}
	n.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return o.Folder, nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, s Session, m Message) <-chan Event {
			folder := s.(string)
			data, err := os.ReadFile(filepath.Join(folder, "main.go"))
			if err != nil {
				t.Error(err)
			}
			name := "basket"
			if strings.Contains(m.Text, "register orders") {
				name = "orders"
			}
			put(t, folder, "main.go", string(data)+" "+name)
			ch := make(chan Event, 1)
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		},
	}
	h := connected(n)
	defer h.Close()
	main := "base"
	line := map[string]string{"base": "shop", "basket": "shop", "orders": "shop"}
	parent := map[string]string{}
	h.workers.Git = func(_ context.Context, dir string, a ...string) (string, string, int) {
		switch a[0] {
		case "var":
			return "Worker", "", 0
		case "log":
			return "", "", 0
		case "diff":
			return "1\t0\torders.go\n", "", 0
		case "rev-parse":
			name := strings.TrimSuffix(strings.TrimPrefix(a[3], "refs/heads/"), "^{commit}")
			if name == "main" {
				name = main
			}
			return name, "", 0
		case "worktree":
			if a[1] == "add" {
				folder := a[len(a)-2]
				if err := os.MkdirAll(folder, 0700); err != nil {
					t.Error(err)
				}
				put(t, folder, "main.go", line[a[len(a)-1]])
			}
		case "add":
		case "write-tree":
			data, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Error(err)
			}
			return string(data), "", 0
		case "commit-tree":
			id := newID()
			line[id], parent[id] = a[1], a[3]
			return id, "", 0
		case "merge-base":
			return "", "", 1
		case "merge-tree":
			left, right := a[len(a)-2], a[len(a)-1]
			if right == "basket" || right == "orders" {
				return line[left], "", 0
			}
			if line[left] != line[parent[right]] {
				return "", "", 1
			}
			return line[right], "", 0
		case "diff-tree":
			return "M\x00main.go\x00", "", 0
		case "show": // no card is in it
			return "", "", 128
		case "update-ref":
			if a[3] != "refs/heads/main" || a[5] != main {
				return "", "", 1
			}
			main = a[4]
		default:
			t.Error(a)
			return "", "", 1
		}
		return "", "", 0
	}
	for _, name := range []string{"basket", "orders"} {
		k := kept{Run: Run{ID: name, Check: &Check{State: CheckPassed}, Branch: name, Commit: name, Base: "base", Into: "main", State: RunFinished, Join: []string{"main.go register " + name}}, Top: n.Folder, Owner: name, Scope: TreeHead{Folder: "src/" + name}, Choice: EngineChoice{Engine: "played"}}
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
	}
	load := func(name string) kept {
		t.Helper()
		k, err := h.load(name)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	join := func(name string) {
		t.Helper()
		var last Event
		for last = range h.JoinTreeAt(t.Context(), name, load(name).decision()) {
		}
		if last.Kind != Finished || last.Stopped {
			t.Fatal(last)
		}
		if load(name).Check != nil {
			t.Fatal("old check survived connection")
		}
	}
	merge := func(name string) error {
		t.Helper()
		k := load(name)
		_, _, err := h.Decide(t.Context(), name, k.decision(), true, "", nil)
		return err
	}
	join("orders")
	join("basket")
	if err := merge("basket"); err != nil {
		t.Fatal(err)
	}
	old := load("orders").decision()
	if err := merge("orders"); err == nil || !strings.Contains(err.Error(), "no longer fits") {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			t.Fatal("connection was not rebuilt")
		}
	}
	if line[main] != "shop basket" || load("orders").Joined == "" {
		t.Fatal("missing replacement for review", line[main])
	}
	if _, _, err := h.Decide(t.Context(), "orders", old, true, "", nil); err == nil {
		t.Fatal("old click merged replacement")
	}
	if err := merge("orders"); err != nil {
		t.Fatal(err)
	}
	if line[main] != "shop basket orders" {
		t.Fatal(line[main])
	}
}

func TestUndoDropsConnectedCheck(t *testing.T) {
	h := connected(shop(t))
	defer h.Close()
	k := kept{Run: Run{ID: "run", Branch: "topic", State: RunFinished, Join: []string{"main.go register"}, Check: &Check{State: CheckPassed}}, Joined: "connected", JoinJob: "job", ConnectBranch: new(true)}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	before, err := h.SavedRuns()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.UndoJoin(k.ID, before[0].Decision); err != nil {
		t.Fatal(err)
	}
	runs, err := h.SavedRuns()
	if err != nil || runs[0].Check != nil {
		t.Fatal("old check remains", err)
	}
}

func TestCheckUsesConnectedCopy(t *testing.T) {
	n := shop(t)
	h := connected(n)
	defer h.Close()
	k := kept{Run: Run{ID: "run", Branch: "topic", Commit: "tip", State: RunFinished, Join: []string{"main.go register"}}, Top: n.Folder, Joined: "connected", JoinJob: "job", ConnectBranch: new(true)}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	var tested string
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		if a[0] == "worktree" && a[1] == "add" {
			tested = a[len(a)-1]
			if err := h.UndoJoin(k.ID, k.decision()); err != nil {
				t.Error(err)
			}
		}
		if a[0] == "rev-parse" && a[1] == "--verify" {
			return "tip", "", 0
		}
		if a[1] == "--show-toplevel" {
			return n.Folder, "", 0
		}
		return "", "", 0
	}
	var last Event
	for last = range h.Check(t.Context(), CheckOrder{Run: k.ID}) {
	}
	if last.Kind != Finished || tested != "connected" {
		t.Fatal(tested, last)
	}
	runs, err := h.SavedRuns()
	if err != nil || runs[0].Check != nil {
		t.Fatal("late result replaced current check", err)
	}
}

func pendingConnection(t *testing.T, during func(*Head)) Event {
	t.Helper()
	n := shop(t)
	h := New()
	n.Engine = Engine{
		Cancel:  func(Session) error { return nil },
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return o.Folder, nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, s Session, _ Message) <-chan Event {
			put(t, s.(string), "main.go", "register")
			during(h)
			ch := make(chan Event, 1)
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		}}
	h.Connect(n)
	t.Cleanup(h.Close)
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			if a[1] == "--show-toplevel" {
				return n.Folder, "", 0
			}
			if a[1] == "--show-prefix" {
				return "", "", 0
			}
			if strings.Contains(a[3], "topic") {
				return "tip", "", 0
			}
			return "base", "", 0
		case "symbolic-ref":
			return "main", "", 0
		case "write-tree":
			return "tree", "", 0
		case "commit-tree":
			return "joined", "", 0
		case "diff-tree":
			return "M\x00main.go\x00", "", 0
		}
		return "", "", 0
	}
	k := kept{Run: Run{ID: "run", Task: Task{Head: "orders"}, Branch: "topic", Commit: "tip", Base: "base", Into: "main", State: RunFinished, Join: []string{"main.go register"}}, Top: n.Folder, Owner: "run", Scope: TreeHead{Head: "orders", Folder: "src/orders"}, Choice: EngineChoice{Engine: "played"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	var last Event
	for last = range h.JoinTreeAt(t.Context(), k.ID, k.decision()) {
	}
	return last
}

func TestCheckDuringConnection(t *testing.T) {
	last := pendingConnection(t, func(h *Head) {
		var end Event
		for end = range h.Check(t.Context(), CheckOrder{Run: "run"}) {
		}
		if end.Kind != Finished {
			t.Error(end)
		}
	})
	if last.Kind != Finished || last.Stopped {
		t.Fatal(last)
	}
}

func TestInterruptedConnection(t *testing.T) {
	h := connected(shop(t))
	defer h.Close()
	k := kept{Run: Run{ID: "run", Branch: "topic", State: RunFinished, Join: []string{"main.go register"}}, JoinJob: "lost", ConnectBranch: new(true)}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	runs, err := h.SavedRuns()
	if err != nil || runs[0].Connection == nil {
		t.Fatal("no choice after restart", err)
	}
}

func TestFailedConnectionPublish(t *testing.T) {
	var other *Head
	last := pendingConnection(t, func(h *Head) {
		other = connected(h.needs)
		t.Cleanup(other.Close)
		runs, err := other.SavedRuns()
		if err != nil || runs[0].Connection != nil {
			t.Error("live connection lost", err)
			return
		}
		if _, err := h.ChoosePlace(t.Context(), "run", runs[0].Decision, "selection"); err != nil {
			t.Error(err)
		}
	})
	runs, err := other.SavedRuns()
	if last.Kind != Failed || err != nil || runs[0].Connection == nil {
		t.Fatal("connection unavailable", last, err)
	}
}

func TestBroughtWorkCanReachSourceCheck(t *testing.T) {
	n := shop(t)
	n.Resolve = func(context.Context, Task) (TreeHead, error) {
		return TreeHead{Head: ".", Folder: ".", Revision: 1, Digest: "shop", Reference: "root"}, nil
	}
	h := connected(n)
	defer h.Close()
	worker := kept{Run: Run{ID: "worker", Branch: "orders", State: RunFinished}, Owner: "worker", Scope: TreeHead{Folder: "src/orders"}}
	brought := kept{Run: Run{ID: "local", Branch: "saved", Brought: true, Commit: "shown", State: RunFinished}}
	for _, k := range []kept{worker, brought} {
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
	}
	h.workers.Git = func(context.Context, string, ...string) (string, string, int) { return "changed", "", 0 }
	if _, _, err := h.Decide(t.Context(), brought.ID, brought.decision(), true, "", nil); err != deliver.SourceChanged {
		t.Fatal(err)
	}
}

func TestWithdrawConnection(t *testing.T) {
	for _, action := range []string{"undo", "decline"} {
		t.Run(action, func(t *testing.T) {
			last := pendingConnection(t, func(h *Head) {
				runs, err := h.SavedRuns()
				if err != nil {
					t.Error(err)
					return
				}
				if action == "undo" {
					err = h.UndoJoin("run", runs[0].Decision)
				} else {
					_, _, err = h.Decide(t.Context(), "run", runs[0].Decision, false, "", nil)
				}
				if err != nil {
					t.Error(err)
				}
			})
			if last.Kind != Finished || !last.Stopped {
				t.Fatal(last)
			}
		})
	}
}

func TestDigestStart(t *testing.T) {
	h := connected(shop(t))
	task, err := h.AddTask(Task{Title: "Orders"})
	if err != nil {
		t.Fatal(err)
	}
	k := kept{Run: Run{ID: "run", Task: task, State: Running}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	h.jobs[k.ID] = &job{id: k.ID, about: about{what: "build", terms: Terms{ask: true}}}
	h.workers.Git = func(context.Context, string, ...string) (string, string, int) { return "main", "", 0 }
	digest, err := h.Digest()
	if err != nil || !strings.Contains(digest, "press Start") || strings.Contains(digest, "Yes") {
		t.Error(digest, err)
	}
	if why := h.Functions(t.Context())[2].Why; !strings.Contains(why, "Start") || strings.Contains(why, "Yes") {
		t.Error(why)
	}
}

func TestConnectionStatus(t *testing.T) {
	check := func(h *Head, want string) {
		t.Helper()
		for _, read := range []func() (string, error){h.Digest, h.waiting} {
			text, err := read()
			if err != nil || !strings.Contains(text, want) || want == "connecting the branch" && strings.Contains(text, "This waits for the user:") {
				t.Error(text, err)
			}
		}
	}
	h := connected(shop(t))
	defer h.Close()
	if err := h.save(kept{Run: Run{ID: "run", State: RunFinished, Branch: "topic", Join: []string{"main.go register"}}}); err != nil {
		t.Fatal(err)
	}
	check(h, "Connect the branch or Keep separate")
	pendingConnection(t, func(h *Head) { check(h, "connecting the branch") })
}

func TestConnectionRepairKeepsTheChoice(t *testing.T) {
	n := shop(t)
	n.CheckTree = func(context.Context, TreeChange) (string, error) {
		return "", TreeFindings{{File: "orders/pay.js", Line: 1, Rule: "points sideways.", Fix: "Copy the calculation."}, {File: "app.js", Line: 2, Rule: "points sideways.", Fix: "Use the parent registration."}}
	}
	var sent []string
	n.Engine = Engine{
		OpenFor: func(context.Context, Opening) (Session, error) { return "joiner", nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, _ Session, m Message) <-chan Event {
			sent = append(sent, m.Text)
			ch := make(chan Event, 1)
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		}}
	h := connected(n)
	defer h.Close()
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			if strings.Contains(a[3], "main") {
				return "base", "", 0
			}
			return "worker", "", 0
		case "worktree", "add":
			return "", "", 0
		case "write-tree":
			return "tree", "", 0
		case "commit-tree":
			return "joined", "", 0
		case "diff-tree":
			return "M\x00app.js\x00", "", 0
		case "show":
			if a[1] == "joined:node.json" {
				return `{"children":["orders"]}`, "", 0
			}
			if a[1] == "joined:app.js" {
				return "register(orders)", "", 0
			}
			return "start()", "", 0
		}
		t.Error(a)
		return "", "", 1
	}
	k := kept{Run: Run{ID: "run", Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished, Breaks: TreeFindings{{File: "orders/pay.js", Line: 1, Rule: "points sideways.", Fix: "Copy the calculation."}}, Join: []string{"app.js register orders"}}, Top: n.Folder, Owner: "run", Scope: TreeHead{Head: "orders", Folder: "orders"}, Choice: EngineChoice{Engine: "played"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Decide(t.Context(), k.ID, k.decision(), true, "", nil); err == nil {
		t.Fatal("merged before connecting")
	}
	choices, err := h.SavedRuns()
	if err != nil || choices[0].Connection == nil {
		t.Fatal(err)
	}
	var last Event
	for last = range h.JoinTreeAt(t.Context(), k.ID, choices[0].Decision) {
	}
	runs, err := h.SavedRuns()
	if last.Kind != Finished || len(sent) != 2 || !strings.Contains(sent[1], "Use the parent registration.") || !strings.Contains(sent[1], "topic") || err != nil || runs[0].Repair == nil || runs[0].Connection != nil {
		t.Fatal(last, len(sent), err)
	}
	if strings.Contains(sent[1], "Copy the calculation.") {
		t.Error("connector was asked to edit worker code")
	}
	for last = range h.FixAgain(t.Context(), k.ID, runs[0].Decision, "Keep the route") {
	}
	runs, _ = h.SavedRuns()
	if last.Kind != Finished || len(sent) != 3 || strings.Contains(sent[2], "Copy the calculation.") || !strings.Contains(sent[2], "Keep the route") || !strings.Contains(sent[2], "Use the parent registration.") || runs[0].Repair == nil {
		t.Fatal(last, len(sent))
	}
	if err := h.UndoJoin(k.ID, runs[0].Decision); err != nil {
		t.Fatal(err)
	}
	runs, _ = h.SavedRuns()
	if runs[0].Repair != nil || runs[0].Connection == nil {
		t.Fatal(runs)
	}
}

func TestConnectionConflictDropsFindings(t *testing.T) {
	n := shop(t)
	h := connected(n)
	defer h.Close()
	branch := "topic"
	fake := workerGit(t, n.Folder, &branch)
	h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		switch a[0] {
		case "merge-base":
			return "", "", 1
		case "merge-tree":
			if a[len(a)-1] == "joined" {
				return "", "", 1
			}
			return "tree", "", 0
		case "commit-tree":
			return "combined", "", 0
		}
		return fake(ctx, dir, a...)
	}
	k := kept{Top: n.Folder, Owner: "run", Scope: TreeHead{Folder: "src/orders"}, Joined: "joined", JoinJob: "job", ConnectBranch: new(true), Run: Run{ID: "run", Branch: branch, Base: "old", Into: "main", Commit: "worker", State: RunFinished, Join: []string{"src/main.go register orders"}, Breaks: TreeFindings{{File: "src/main.go", Line: 2, Rule: "points sideways."}}, Unclear: "Check the call."}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Decide(t.Context(), k.ID, k.decision(), true, "", nil); err == nil || !strings.Contains(err.Error(), "no longer fits") {
		t.Fatal(err)
	}
	runs, err := h.SavedRuns()
	if err != nil || runs[0].Repair != nil || runs[0].Connection == nil || runs[0].Unclear != "" {
		t.Fatal("stale connection findings", runs[0].Breaks, runs[0].Unclear, err)
	}
}
