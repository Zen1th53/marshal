//go:build !governed && (linux || darwin)

package app

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// waitingDriver ends its first launch at an approval and finishes the next.
type waitingDriver struct{ launches int }

func (d *waitingDriver) Mode() marshal.WorkerMode { return marshal.Governed }
func (d *waitingDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	d.launches++
	h := driver.NewHandle(req)
	if err := workerterminal.ReportIdentity(ctx, workerterminal.Identity{ExecutionRunID: "synthetic-execution", CanonicalTaskID: req.Task.PlanTaskID}); err != nil {
		return nil, err
	}
	if d.launches == 1 {
		h.SetRunErr(&process05ApprovalWait{run: "synthetic-execution", task: req.Task.PlanTaskID, approval: "synthetic-approval"})
	}
	h.Complete()
	return h, nil
}
func (d *waitingDriver) Wait(_ context.Context, h *driver.Handle) (marshal.HandIn, error) {
	_, err, _ := h.Outcome()
	return marshal.HandIn{}, err
}
func (d *waitingDriver) Cancel(*driver.Handle) error { return nil }

// A worker that waits for an approval is seen as waiting without a window, and
// its continuation is the same attempt.
func TestWindowlessApprovalWaitKeepsItsAttempt(t *testing.T) {
	shim := tmuxshim.Install(t)
	root := t.TempDir()
	n := newHostNativeTransport(&Runtime{})
	defer n.Close()
	wrapped := n.TaskDriver(&waitingDriver{}, NativeTaskOptions{Root: root, Windowless: true})
	req := attemptTestRequest(t)
	h, err := wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrapped.Wait(t.Context(), h); err == nil {
		t.Fatal("the approval wait was lost")
	}
	waiting := oneAttempt(t, root)
	if waiting.Outcome != "waiting" || len(n.Tasks()) != 1 || n.Tasks()[0].Record.Outcome != "waiting" {
		t.Fatalf("waiting worker = %+v, listed %+v", waiting, n.Tasks())
	}
	h, err = wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrapped.Wait(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if ended := oneAttempt(t, root); ended.AttemptID != waiting.AttemptID || !ended.StartedAt.Equal(waiting.StartedAt) || ended.Outcome != "completed" {
		t.Fatalf("continued attempt = %+v, first %+v", ended, waiting)
	}
	shim.AssertNoCalls()
}
