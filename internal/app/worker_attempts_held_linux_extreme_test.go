//go:build linux && !governed

package app

import (
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

// realHeldFixture dispatches a real process behind the real startup barrier,
// through the driver that needs no window.
func realHeldFixture(t *testing.T) (launchFixture, *NativeTransport, string) {
	t.Helper()
	f := newLaunchFixture(t)
	if err := os.MkdirAll(statepath.Path(f.s.Repository), 0o700); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	n := newHostNativeTransport(&Runtime{})
	t.Cleanup(func() { _ = n.Close() })
	wrapped := n.TaskDriver(savedReplyWorker("synthetic reply"), NativeTaskOptions{Root: root, Windowless: true})
	if !driver.HoldsLaunch(wrapped) {
		t.Fatal("the real worker is not held")
	}
	f.s.Drivers["worker"] = wrapped
	f.s.LaunchSupervisor = &driver.LaunchSupervisor{Journal: f.journal, Processes: driver.HostProcesses()}
	return f, n, root
}

// The process behind the barrier is already known when its launch is refused,
// but no worker ran: no attempt is remembered, and the next launch is normal.
func TestWindowlessRealHeldLaunch(t *testing.T) {
	shim := tmuxshim.Install(t)
	f, n, root := realHeldFixture(t)
	f.journal.crashAt = driver.LaunchReceipted
	if _, err := f.s.Dispatch(t.Context(), "run", "a", "write"); err == nil {
		t.Fatal("launch without a receipt succeeded")
	}
	if records, err := WorkerAttempts(root); err != nil || len(records) != 0 || len(n.Tasks()) != 0 || len(n.runtime.WorkerBeats("run")) != 0 {
		t.Fatalf("refused launch left %+v, %v", records, err)
	}
	if err := f.s.RecoverPendingOperations(t.Context()); err != nil {
		t.Fatal(err)
	}
	d, err := f.s.Dispatch(t.Context(), "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	receipt, ok := d.Handle.LaunchReceipt()
	if record := oneAttempt(t, root); !ok || record.Supervisor.PID != receipt.Process.PID {
		t.Errorf("record %+v, receipt %+v %v", record, receipt, ok)
	}
	if handin, err := f.s.CollectHandIn(t.Context(), "run", d); err != nil || handin.ResultCommit == "" {
		t.Fatalf("hand-in %+v: %v", handin, err)
	}
	if got := oneAttempt(t, root).Outcome; got != "completed" {
		t.Errorf("outcome = %q", got)
	}
	shim.AssertNoCalls()
}

// A finished worker that still holds its slot is announced by the next start,
// never by recovery inside the process that may still be collecting it.
func TestOnlyAStartNamesAnUncollectedResult(t *testing.T) {
	f, _, _ := realHeldFixture(t)
	d, err := f.s.Dispatch(t.Context(), "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	<-d.Handle.Done()
	run, rev, err := f.s.load(t.Context(), "run")
	if err != nil || run.Operation != nil {
		t.Fatalf("operation %+v, %v", run.Operation, err)
	}
	if _, _, err := f.s.recoverOperation(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
	if got := taskNotices(t, f.s); len(got) != 0 {
		t.Errorf("announced a worker that may still be collected: %+v", got)
	}
	ids, err := f.s.Store.MarshalUnfinishedRuns(t.Context(), f.s.ProjectID)
	if err != nil || len(ids) != 1 {
		t.Fatalf("runs to recover = %v, %v", ids, err)
	}
	if err := f.s.RecoverPendingOperations(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := taskNotices(t, f.s); len(got) != 1 || !strings.Contains(got[0].Summary, "synthetic reply") {
		t.Errorf("notices after a start = %+v", got)
	}
}
