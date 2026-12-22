//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// A worker that fails without a hand-in leaves a task the owner can build
// again or drop, with the partial work kept.
func TestFailedManualBuildCanBeBuiltAgainOrDropped(t *testing.T) {
	for _, next := range []string{"build", "build.from-scratch", "drop"} {
		t.Run(next, func(t *testing.T) {
			manualReviewStub(t)
			ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
			good := service.Drivers["codex"].(manualTestWorker)
			var failed string
			broken := good.Governed
			broken.Run = func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
				failed = req.Worktree
				if err := os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("partial"), 0o600); err != nil {
					return nil, err
				}
				return nil, errors.New("the worker ended without a result")
			}
			service.Drivers["codex"] = manualTestWorker{broken}
			if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err == nil {
				t.Fatal("a failed worker was reported as built")
			}
			if got := manualTaskOf(t, ctx, service, order.RunID, order.TaskID).State; got == marshal.Dispatched {
				t.Fatalf("task is %s with nothing running", got)
			}
			if data, err := os.ReadFile(filepath.Join(failed, "order-1.txt")); err != nil || string(data) != "partial" {
				t.Fatalf("partial work = %q, %v", data, err)
			}
			service.Drivers["codex"] = good
			_, err := manualStageAt(t, ctx, r, service, order.RunID, next, order.TaskID)
			want := marshal.HandedIn
			if next == "drop" {
				// The task is dropped; its checkout holds work that is saved
				// nowhere else, so it stays and the reply says so.
				want = marshal.Cancelled
				if err == nil || !strings.Contains(err.Error(), "is dropped, but its worktree could not be removed") {
					t.Fatalf("drop after the failure: %v", err)
				}
				if data, err := os.ReadFile(filepath.Join(failed, "order-1.txt")); err != nil || string(data) != "partial" {
					t.Fatalf("partial work after the drop = %q, %v", data, err)
				}
			} else if err != nil {
				t.Fatalf("%s after the failure: %v", next, err)
			}
			if got := manualTaskOf(t, ctx, service, order.RunID, order.TaskID).State; got != want {
				t.Fatalf("after %s the task is %s, want %s", next, got, want)
			}
		})
	}
}
