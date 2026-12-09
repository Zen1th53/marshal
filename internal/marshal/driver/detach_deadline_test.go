package driver

import (
	"context"
	"errors"
	"strings"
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

// The owner's stop (or a run cancel) that comes after the attempt's deadline
// has passed still ends the detached follow-up.
func TestDetachDeadlineStopAfterDeadlineEndsFollowUp(t *testing.T) {
	stopCtx, stop := context.WithCancelCause(context.Background())
	errStop := errors.New("stopped by owner")
	attempt, release := context.WithTimeout(WithStopAnchor(stopCtx), 10*time.Millisecond)
	defer release()
	ctx := DetachDeadline(attempt)
	<-attempt.Done()
	time.Sleep(20 * time.Millisecond)
	if err := ctx.Err(); err != nil {
		t.Fatalf("the deadline alone ended the follow-up: %v", err)
	}
	stop(errStop)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("a stop after the deadline did not reach the follow-up")
	}
	if cause := context.Cause(ctx); !errors.Is(cause, errStop) {
		t.Fatalf("cause = %v", cause)
	}
	// Detaching an attempt whose deadline has already passed is stoppable too.
	stopCtx, stop = context.WithCancelCause(context.Background())
	expired, release2 := context.WithTimeout(WithStopAnchor(stopCtx), time.Millisecond)
	defer release2()
	<-expired.Done()
	late := DetachDeadline(expired)
	stop(errStop)
	select {
	case <-late.Done():
	case <-time.After(time.Second):
		t.Fatal("a stop did not reach a follow-up detached after the deadline")
	}
}

// After the deadline the follow-up has an upper bound in every edition: a
// hung re-run check is ended with a plain message.
func TestDetachDeadlineBoundEndsHungCheck(t *testing.T) {
	old := FollowUpLimit
	FollowUpLimit = 300 * time.Millisecond
	t.Cleanup(func() { FollowUpLimit = old })
	task, wt := newTask(t)
	var attempt context.Context
	var release context.CancelFunc
	// A check runner that hangs until its context ends, in either edition.
	hung := WithCheckRunner(WithStopAnchor(context.Background()), func(ctx context.Context, _ string, command string) marshal.CommandRecord {
		<-ctx.Done()
		return marshal.CommandRecord{Command: command, ExitCode: -1}
	})
	attempt, release = context.WithTimeout(hung, 50*time.Millisecond)
	defer release()
	ctx := DetachDeadline(attempt)
	done := make(chan marshal.CommandRecord, 1)
	go func() { done <- runCheck(ctx, wt, task.BaseCommit, "sleep 30", 0) }()
	select {
	case rec := <-done:
		if rec.ExitCode == 0 || !strings.Contains(rec.Output, "ran too long after the attempt's time limit") {
			t.Fatalf("record = %+v", rec)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the follow-up bound did not end a hung check")
	}
	if !errors.Is(context.Cause(ctx), ErrFollowUpLimit) {
		t.Fatalf("cause = %v", context.Cause(ctx))
	}
}
