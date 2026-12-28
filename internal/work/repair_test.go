//go:build unix

package work

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRepairInWorkerSession(t *testing.T) {
	n := shop(t)
	broken := TreeFindings{{File: "src/orders/pay.go", Line: 6, Rule: "points sideways to accounts.", Fix: "Copy the calculation here."}, {File: "src/orders/tax.go", Line: 9, Rule: "points up.", Fix: "Pass the value in."}}
	n.CheckTree = func(_ context.Context, c TreeChange) (string, error) {
		if c.Result != "worker" || len(c.OrderedFiles) != 1 || c.OrderedFiles[0] != "src/main.go" {
			t.Error(c)
		}
		return "", broken
	}
	var branch string
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return new(int), nil }
	var first Session
	n.Engine.Close = func(Session) {}
	turns := 0
	n.Engine.Send = func(_ context.Context, s Session, m Message) <-chan Event {
		turns++
		if !strings.Contains(m.Text, "src/orders/node.json") || !strings.Contains(m.Text, "src/main.go") {
			t.Error("missing card or ordered files")
		}
		if turns == 1 {
			first = s
		} else {
			for _, part := range []string{"src/orders/pay.go, line 6", "points sideways", "Copy the calculation here.", "tax.go, line 9", "Pass the value in.", branch} {
				if !strings.Contains(m.Text, part) {
					t.Error(m.Text)
				}
			}
			if s != first || turns > 2 {
				t.Error("unexpected session or extra retry")
				ch := make(chan Event)
				close(ch)
				return ch
			}
		}
		ch := make(chan Event, 2)
		if turns == 1 {
			ch <- Event{Kind: TextPiece, Text: "Built orders. Tests unavailable.\nJoin: src/main.go call orders\nJoin: src/node.json list orders"}
		} else {
			ch <- Event{Kind: TextPiece, Text: "Updated the import."}
		}
		ch <- Event{Kind: Finished, Facts: Facts{TokensIn: 5}}
		close(ch)
		return ch
	}
	h := connected(n)
	defer h.Close()
	fake := workerGit(t, n.Folder, &branch)
	h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		if a[0] == "worktree" && a[1] == "add" {
			folder := a[len(a)-2]
			if err := os.MkdirAll(filepath.Join(folder, "src"), 0700); err != nil {
				t.Error(err)
			}
			put(t, folder, "src/main.go", "package main")
		}
		return fake(ctx, dir, a...)
	}
	task, err := h.AddTask(Task{Head: "orders", Title: "Pay"})
	if err != nil || h.Arrange(task.ID, nil, []string{"src/main.go"}) != nil {
		t.Fatal(err)
	}
	lines := 0
	var last Event
	for last = range h.Build(t.Context(), BuildOrder{Task: task, Engine: EngineChoice{Engine: "test"}}) {
		if strings.Contains(last.Activity.Title, "Sent back to be fixed: src/orders/pay.go, line 6 points sideways to accounts.") {
			lines++
		}
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || turns != 2 || lines != 1 || last.Kind != Finished {
		t.Fatal(turns, lines, last, err)
	}
	r := runs[0]
	if !strings.Contains(r.Report, "Tests unavailable.") || !strings.Contains(r.Report, "Updated the import.") {
		t.Error("incomplete report", r.Report)
	}
	if len(r.Join) != 2 {
		t.Fatal("lost connection requests", r.Join, r.Why)
	}
	if r.Repair == nil || r.Repair.Accept != "Accept" || r.Repair.Fix != "Fix again" || r.Repair.Decline != "Decline" || r.ID != last.Job || r.Branch != branch || r.State != RunFinished || len(r.Breaks) != 2 || r.Connection != nil || r.TokensIn != 10 || !strings.Contains(result(r), "tax.go, line 9") {
		t.Fatal(r)
	}
	if _, _, err := h.Decide(t.Context(), r.ID, r.Decision, true, "", nil); err == nil || !strings.Contains(err.Error(), "connect") {
		t.Fatal("expected a connection choice", err)
	}
	runs, err = h.SavedRuns()
	if err != nil || runs[0].Connection == nil || runs[0].State != RunFinished || runs[0].Decision == r.Decision {
		t.Fatal("missing connection choice", err)
	}
	if h.AnswerJoin(r.ID, r.Decision, false) == nil || h.AnswerJoin(r.ID, runs[0].Decision, false) != nil {
		t.Fatal("wrong choice version")
	}
	runs, err = h.SavedRuns()
	if err != nil || len(runs[0].Breaks) != 2 || runs[0].Connection != nil {
		t.Fatal("missing findings after Keep separate")
	}
}

func workerGit(t *testing.T, folder string, branch *string) func(context.Context, string, ...string) (string, string, int) {
	return func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "var":
			return "Worker", "", 0
		case "rev-parse":
			switch a[len(a)-1] {
			case "--show-toplevel":
				return folder, "", 0
			case "--show-prefix":
				return "", "", 0
			case "MERGE_HEAD":
				return "", "", 1
			case "refs/heads/" + *branch + "^{commit}":
				return "worker", "", 0
			}
			return "base", "", 0
		case "symbolic-ref":
			if len(a) == 4 {
				return "main", "", 0
			}
			return "refs/heads/" + *branch, "", 0
		case "worktree":
			if a[1] == "add" && a[2] == "-b" { // a copy to compile takes no branch
				*branch = a[3]
			}
			return "", "", 0
		case "show-ref":
			return "", "", 1
		case "diff-tree":
			return "src/orders/pay.go\x00", "", 0
		case "status", "add", "commit", "log":
			return "", "", 0
		case "diff":
			if strings.Contains(strings.Join(a, " "), "--numstat") {
				return "1\t0\tsrc/orders/pay.go\n", "", 0
			}
			return "", "", 0
		}
		t.Error(a)
		return "", "", 1
	}
}

func TestAcceptShownBreaks(t *testing.T) { acceptBreaks(t, false) }
func TestInterruptedAccept(t *testing.T) { acceptBreaks(t, true) }

func acceptBreaks(t *testing.T, interrupt bool) {
	n := shop(t)
	branch, dest := "work", "base"
	findings := TreeFindings{{File: "src/orders/pay.go", Line: 1, Rule: "points sideways.", Fix: "Copy the calculation."}}
	n.CheckTree = func(context.Context, TreeChange) (string, error) { return "", findings }
	var recorded TreeFindings
	refreshed := 0
	var h *Head
	var reader chan error
	n.FollowTree = func(context.Context) error { refreshed++; return nil }
	n.AcceptedBreaks = func(_ context.Context, c TreeChange, breaks TreeFindings) error {
		if dest != "merged" || c.Result != "merged" || c.Scope.Head != "orders" {
			t.Error(dest, c)
		}
		if !interrupt && reader == nil {
			reader = make(chan error, 1)
			go func(done chan error) { _, err := h.SavedRuns(); done <- err }(reader)
			select {
			case err := <-reader:
				if err != nil {
					t.Error(err)
				}
				reader = nil
			case <-time.After(100 * time.Millisecond):
			}
		}
		recorded = breaks
		return nil
	}
	h = connected(n)
	defer h.Close()
	fake := workerGit(t, n.Folder, &branch)
	h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			if a[len(a)-1] == "refs/heads/main^{commit}" {
				return dest, "", 0
			}
		case "merge-base":
			if dest == "merged" {
				return "", "", 0
			}
			return "", "", 1
		case "merge-tree":
			return "tree", "", 0
		case "commit-tree":
			return "merged", "", 0
		case "update-ref":
			dest = a[4]
			if interrupt {
				panic("interrupted")
			}
			return "", "", 0
		}
		return fake(ctx, dir, a...)
	}
	k := kept{Top: n.Folder, Owner: "pay", Scope: TreeHead{Head: "orders", Folder: "src/orders"}, Run: Run{ID: "pay", Branch: branch, Into: "main", State: RunFinished, Commit: "worker", Base: "base", Breaks: findings}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	view := func() Run {
		runs, err := h.SavedRuns()
		if err != nil || len(runs) != 1 {
			t.Fatal(err)
		}
		return runs[0]
	}
	accept := func(r Run) error { _, _, err := h.Decide(t.Context(), r.ID, r.Decision, true, "", nil); return err }
	first := view()
	h.mergeAfter(k.ID, &Review{}, true, approval{tip: "worker"})
	if dest != "base" || recorded != nil || !strings.Contains(view().Follow, "Accept") {
		t.Fatal("merged without a click", dest, view().Follow)
	}

	findings[0].Line = 3
	if accept(first) == nil || dest != "base" || recorded != nil {
		t.Fatal("accepted unseen break")
	}
	next := view()
	if next.Decision == first.Decision || next.Breaks[0].Line != 3 || accept(first) == nil {
		t.Fatal(next)
	}
	if interrupt {
		func() {
			defer func() {
				if recover() != "interrupted" {
					t.Fatal("merge did not reach the ref update")
				}
			}()
			_ = accept(next)
		}()
		if view().State != RunAccepted || view().State != RunAccepted || refreshed != 1 || len(recorded) != 1 || recorded[0].Line != 3 {
			t.Fatal("missing recovered map update", recorded, refreshed)
		}
		return
	}
	if err := accept(next); err != nil || dest != "merged" || len(recorded) != 1 || recorded[0].Line != 3 || view().State != RunAccepted {
		t.Fatal(err, dest, recorded)
	}
	if reader != nil {
		if err := <-reader; err != nil {
			t.Fatal(err)
		}
	}
	if refreshed != 1 {
		t.Fatal("map refresh count", refreshed)
	}
}

func TestFixAgainUsesShownFindingsOnce(t *testing.T) {
	n := shop(t)
	findings := TreeFindings{{File: "src/orders/pay.go", Line: 1, Rule: "points sideways.", Fix: "Copy the calculation."}}
	n.CheckTree = func(_ context.Context, change TreeChange) (string, error) {
		if !slices.Contains(change.OrderedFiles, "src/price.go") {
			t.Error("lost earlier order", change.OrderedFiles)
		}
		for _, file := range []string{"README.md", "src/README.md", "docs/"} {
			if !slices.Contains(change.OrderedFiles, file) {
				t.Error("missing", file, change.OrderedFiles)
			}
		}
		return "", findings
	}
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return "session", nil }
	n.Engine.Close = func(Session) {}
	turns := 0
	n.Engine.Send = func(_ context.Context, _ Session, m Message) <-chan Event {
		turns++
		if !strings.Contains(m.Text, "Copy the calculation.") || !strings.Contains(m.Text, "Keep the receipt") {
			t.Error(m.Text)
		}
		ch := make(chan Event, 1)
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	h := connected(n)
	defer h.Close()
	branch := "work"
	h.workers.Git = workerGit(t, n.Folder, &branch)
	task := Task{Head: "orders", Title: "Pay"}
	scope, _ := n.Resolve(t.Context(), task)
	k := kept{Top: n.Folder, Owner: "pay", Choice: EngineChoice{Engine: "test"}, Scope: scope, Run: Run{Task: task, Note: "also make src/price.go call it, mention it in README.md and update docs/", ID: "pay", Branch: branch, Into: "main", State: RunFinished, Commit: "worker", Base: "base", Breaks: findings}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	runs, _ := h.SavedRuns()
	fix := func(d string) Event {
		var e Event
		for e = range h.FixAgain(t.Context(), "pay", d, "Keep the receipt") {
		}
		return e
	}
	if fix("old").Kind != Failed || turns != 0 {
		t.Fatal("stale repair")
	}
	if e := fix(runs[0].Decision); e.Kind != Finished || turns != 1 {
		t.Fatal(e, turns)
	}
	if fix(runs[0].Decision).Kind != Failed || turns != 1 {
		t.Fatal("duplicate repair")
	}
}

func TestStopRepairAndDecline(t *testing.T) {
	n := shop(t)
	n.CheckTree = func(context.Context, TreeChange) (string, error) {
		return "", TreeFindings{{File: "pay.go", Line: 1, Rule: "points up.", Fix: "Pass the value in."}}
	}
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return "worker", nil }
	n.Engine.Close = func(Session) {}
	waiting := make(chan Event, 1)
	n.Engine.Cancel = func(Session) error { waiting <- Event{Kind: Finished, Stopped: true}; return nil }
	n.Engine.Send = func(_ context.Context, _ Session, m Message) <-chan Event {
		if strings.Contains(m.Text, "Pass the value in.") {
			return waiting
		}
		ch := make(chan Event, 1)
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	h := connected(n)
	defer h.Close()
	var branch string
	h.workers.Git = workerGit(t, n.Folder, &branch)
	var last Event
	for last = range h.Build(t.Context(), BuildOrder{Task: Task{Head: "orders", Title: "Pay"}, Engine: EngineChoice{Engine: "test"}}) {
		if strings.Contains(last.Activity.Title, "Sent back") {
			h.Stop(last.Job)
		}
	}
	runs, err := h.SavedRuns()
	if err != nil || !last.Stopped || len(runs) != 1 || runs[0].State != RunStopped || runs[0].Wants != WantsWord {
		t.Fatal(last, err, runs)
	}
	if _, _, err := h.Decide(t.Context(), last.Job, runs[0].Decision, false, "", nil); err != nil {
		t.Fatal(err)
	}
}
