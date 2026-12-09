package driver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A worker that handed in before the attempt deadline keeps its hand-in
// even when Marshal's own re-run of the checks outlasts the deadline.
func TestFinishedHandInOutlivesAttemptDeadline(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		// Governed checks run only inside the isolation sandbox, which this
		// host may lack: the check would fail at once and prove nothing.
		t.Skip("governed checks need the isolation sandbox")
	}
	task, wt := newTask(t)
	task.Checks = []marshal.Check{{Command: "sleep 2"}}
	t.Setenv("MARSHAL_TEST_FAKE_STREAM", streamFile(t, `{"type":"result","result":"done"}`+"\n"))
	d := Claude(fakeBinary(t))
	d.CheckTimeout = time.Minute
	req := Request{Task: task, Worktree: wt, Brief: "nothing"}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	h, err := d.Launch(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.Wait(ctx, h)
	if err != nil {
		t.Fatalf("hand-in discarded by the deadline: %v", err)
	}
	if ctx.Err() == nil {
		t.Fatal("the check did not outlast the deadline; the test proves nothing")
	}
	if len(out.CheckResults) != 1 || !out.CheckResults[0].Passed {
		t.Fatalf("check results = %+v", out.CheckResults)
	}
}

func TestDetachDeadlineKeepsCancellation(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Hour)
	ctx := DetachDeadline(parent)
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("deadline kept")
	}
	cancel()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("a stop did not reach the detached context")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("err = %v", ctx.Err())
	}
	expired, stop := context.WithTimeout(context.Background(), time.Millisecond)
	defer stop()
	<-expired.Done()
	if err := DetachDeadline(expired).Err(); err != nil {
		t.Fatalf("expired deadline still ends the follow-up: %v", err)
	}
}
