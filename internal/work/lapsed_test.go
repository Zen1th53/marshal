//go:build unix

package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

// An order to merge after a review ends with the Marshal in which it was given. The review
// runs again, and only a new click merges, whether Marshal was closed or killed.
func TestInterruptedReviewNeedsANewClick(t *testing.T) {
	for _, killed := range []bool{false, true} {
		n, branch := shop(t), "work"
		begun := make(chan bool, 9)
		answer := make(chan Event, 9)
		n.Engine = Engine{
			OpenFor: func(context.Context, Opening) (Session, error) { return "reviewer", nil },
			Cancel:  func(Session) error { answer <- Event{Kind: Finished, Stopped: true}; return nil },
			Close:   func(Session) {},
			Send: func(context.Context, Session, Message) <-chan Event {
				begun <- true
				return answer
			},
		}
		open := func() *Head {
			h := connected(n)
			fake := workerGit(t, n.Folder, &branch)
			h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
				if a[0] == "update-ref" || a[0] == "merge-tree" {
					t.Error("merged without a click")
				}
				if a[0] == "diff" && strings.Contains(strings.Join(a, " "), "--name") {
					return "src/orders/pay.go\x00", "", 0
				}
				return fake(ctx, dir, a...)
			}
			return h
		}
		view := func(h *Head) Run {
			t.Helper()
			runs, err := h.SavedRuns()
			if err != nil || len(runs) != 1 {
				t.Fatal(runs, err)
			}
			return runs[0]
		}
		first := open()
		k := kept{Top: n.Folder, Owner: "pay", Scope: TreeHead{Head: "orders", Folder: "src/orders"}, Run: Run{ID: "pay", Task: Task{Title: "Pay"}, Branch: branch, Into: "main", State: RunFinished, Commit: "worker", Base: "base", Follow: "A review follows by itself."}}
		if err := first.save(k); err != nil {
			t.Fatal(err)
		}
		events := first.Review(t.Context(), ReviewOrder{Run: "pay", Engine: EngineChoice{Engine: "test"}, Merge: true})
		go func() {
			for range events {
			}
		}()
		<-begun
		before := view(first)
		if killed { // the record stays as it was while the review ran
			saved, err := first.load("pay")
			if err != nil {
				t.Fatal(err)
			}
			first.Close()
			for len(answer) > 0 {
				<-answer
			}
			saved.ReviewLock = "gone"
			if err := first.save(saved); err != nil {
				t.Fatal(err)
			}
		} else {
			first.Close()
		}
		second := open()
		plain := func(r Run) {
			t.Helper()
			if !strings.Contains(r.Follow, "earlier order to merge no longer counts") || !strings.Contains(r.Follow, "Accept") {
				t.Errorf("killed %v: %q", killed, r.Follow)
			}
		}
		plain(view(second))
		if n := second.ResumeReviews(); n != 1 {
			t.Fatal(killed, n)
		}
		<-begun
		answer <- Event{Kind: TextPiece, Text: "No findings."}
		answer <- Event{Kind: Finished}
		deadline := time.Now().Add(5 * time.Second)
		for view(second).Review == nil && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		second.wait.Wait()
		r := view(second)
		if r.Review == nil || r.State != RunFinished {
			t.Fatalf("%+v", r)
		}
		plain(r)
		if saved, _ := second.load("pay"); saved.Reviewed.Merge {
			t.Error("the order to merge goes on")
		}
		if _, _, err := second.Decide(t.Context(), "pay", before.Decision, true, "", nil); err == nil {
			t.Error("a click from before counts")
		}
		if _, _, err := second.Decide(t.Context(), "pay", r.Decision, false, "", nil); err != nil {
			t.Fatal(err)
		}
		if r = view(second); r.Follow != "" {
			t.Error(r.Follow)
		}
		second.Close()
	}
}
