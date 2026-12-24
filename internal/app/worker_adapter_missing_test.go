package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

type driverWithoutAdapter struct {
	driver.Driver
	missing *bool
	begun   *int
}

func (d driverWithoutAdapter) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	if *d.missing {
		return nil, &ACPAdapterProblem{Line: "Claude Code did not start: the ACP adapter needs Node.js 22 or newer, and this machine has none."}
	}
	*d.begun++
	return d.Driver.Launch(ctx, req)
}

// A worker whose adapter cannot start stops the run with the adapter's own line.
// The task was not begun: its attempt is kept, and it runs when the adapter is there.
func TestMissingAdapterPausesTheRunAndKeepsTheAttempt(t *testing.T) {
	s := approvedNoticeRun(t)
	missing, begun := true, 0
	s.Drivers["worker"] = driverWithoutAdapter{s.Drivers["worker"], &missing, &begun}
	if _, err := s.Execute(t.Context(), "run", marshalBrief, nil); err == nil {
		t.Fatal("the run went on without an adapter")
	}
	run, err := s.Snapshot(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	p, task := run.Pause, run.Tasks[0]
	if run.State != marshal.AwaitingUser || p == nil || p.Code != marshal.CodeDispatchFailed || !strings.HasSuffix(p.Reason, "Node.js 22 or newer, and this machine has none.") ||
		len(p.Resolutions) != 1 || !strings.Contains(p.Resolutions[0], "attempt is kept") {
		t.Fatalf("state %s, pause %+v", run.State, p)
	}
	if n := taskReturns(task); n != 0 || task.FailedAttemptCommit != "" || task.State == marshal.Returned || task.State == marshal.HandedIn {
		t.Fatalf("the attempt was spent: %d returns, %+v", n, task)
	}
	missing = false
	if _, err := s.Resume(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	// What this fixture does after the build is not the matter here.
	_, _ = s.Execute(t.Context(), "run", marshalBrief, nil)
	if run, err = s.Snapshot(t.Context(), "run"); err != nil || begun == 0 || run.Tasks[0].ResultCommit == "" {
		t.Fatalf("the task did not run after the adapter came: %v, begun %d", err, begun)
	}
}

func TestAdapterThatOpenedNoSessionIsNotAProviderLimit(t *testing.T) {
	kind, reason := classifyInfraFailure("worker failed: the ACP adapter 0.119.2 opened no session: usage of the socket timed out")
	if kind != adapterNotOpened || infraKindCoolsProvider(kind) || !strings.Contains(reason, "timed out") {
		t.Fatalf("classified as %q: %s", kind, reason)
	}
	if got := infraFailurePhrase("Claude Code", kind); got != "the ACP adapter of Claude Code did not open" {
		t.Fatalf("phrase %q", got)
	}
}
