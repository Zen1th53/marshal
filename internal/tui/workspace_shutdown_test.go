package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/usage"
)

func TestWorkspaceCloseCancelsAndJoinsWorkers(t *testing.T) {
	w := NewWorkspace(nil, "test", "test")
	entered, cancelled, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	if !w.startBackground(context.Background(), func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		close(finished)
	}) {
		t.Fatal("worker refused before shutdown")
	}
	<-entered
	closed := make(chan struct{})
	go func() { w.Close(); close(closed) }()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel worker")
	}
	select {
	case <-closed:
		t.Fatal("shutdown returned before worker finished")
	default:
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not join worker")
	}
	<-finished
	w.Close() // repeated teardown is safe
	if w.startBackground(context.Background(), func(context.Context) { t.Error("worker ran after shutdown") }) {
		t.Fatal("shutdown accepted new work")
	}
}

func TestWorkspaceCloseStopsNativeMonitor(t *testing.T) {
	w := NewWorkspace(nil, "test", "test")
	a := &activeTmuxAgent{doneChan: make(chan struct{})}
	w.monitorAgent(context.Background(), a, t.TempDir(), nil, nil, nil, nil, nil)
	w.Close()
	select {
	case <-a.doneChan:
	default:
		t.Fatal("shutdown abandoned native monitor")
	}
}

func TestWorkspaceMarshalTurnContextLivesUntilClose(t *testing.T) {
	w := NewWorkspace(nil, "test", "test")
	var turn context.Context
	w.startMarshalBackground(context.Background(), func(ctx context.Context) { turn = ctx })
	w.workers.wg.Wait()
	if err := turn.Err(); err != nil {
		t.Fatalf("native turn cancelled when operation returned: %v", err)
	}
	w.Close()
	if err := turn.Err(); err != context.Canceled {
		t.Fatalf("native turn context after shutdown = %v", err)
	}
}

func TestWorkspaceCloseJoinsOwnedQuotaRefresh(t *testing.T) {
	w := NewWorkspace(nil, "test", "test")
	started, canceled, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	p := app.NewPollingServiceWithOptions(app.PollingOptions{QuotaJobs: []app.QuotaJob{{
		Provider: "codex",
		Read:     func(context.Context, time.Time) usage.Quota { return usage.Quota{} },
		Refresh: func(ctx context.Context, _ time.Time) (bool, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			<-release
			return false, ctx.Err()
		},
	}}})
	w.startQuotaPolling(t.Context(), p)
	t.Cleanup(func() {
		close(release)
		p.Stop()
		select {
		case <-closed:
		case <-time.After(time.Second):
			t.Error("workspace did not close after refresh cleanup")
		}
	})
	p.RefreshLimits()
	<-started
	go func() { w.Close(); close(closed) }()
	<-canceled
	select {
	case <-closed:
		t.Fatal("workspace closed before the refresh was cleaned up")
	case <-time.After(100 * time.Millisecond):
	}
}
