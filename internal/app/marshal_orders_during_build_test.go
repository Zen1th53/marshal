//go:build !governed

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// The owner gives several orders while one builds, one more at the moment its
// result is read, and takes one of them back. The build keeps its place and its
// result, and every other order waits as it was given.
func TestOrdersGivenDuringABuildKeepItsResult(t *testing.T) {
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	m := manualParallelRun{t, ctx, r, service, order.RunID}
	first, gate := order.TaskID, filepath.Join(t.TempDir(), "go")
	host := &launchHost{boot: "boot-1"}
	journal := &crashJournal{FileLaunchJournal: driver.FileLaunchJournal{Dir: filepath.Join(t.TempDir(), "launches")}}
	service.Drivers = map[string]driver.Driver{"codex": &heldWorker{host: host, journal: journal, inner: driver.Native{
		Provider: "codex", Binary: "sh", Parse: func([]byte) []marshal.CommandRecord { return nil },
		Args: func(req driver.Request) []string {
			return []string{"-c", fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.02; done; echo done > %s.txt", gate, req.Task.PlanTaskID)}
		}}}}
	service.LaunchSupervisor = &driver.LaunchSupervisor{Journal: journal, Processes: host}
	give := func(id string) error {
		envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
		added, err := r.ManualOrder(ctx, service, envelope, m.runID, "RUN-"+id, manualOrderFor(id))
		if err == nil && (added.TaskID != id || added.RunID != m.runID) {
			err = fmt.Errorf("it became %s of %s", added.TaskID, added.RunID)
		}
		return err
	}

	built := m.start("build", first)
	var worker MarshalDispatch
	for deadline := time.Now().Add(manualParallelStep); ; time.Sleep(5 * time.Millisecond) {
		if d, ok := service.liveDispatches().Load(service.marshalLiveKey(m.runID, first)); ok {
			worker = d.(MarshalDispatch)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker did not start")
		}
	}
	waitManualBuildSetup(t, service, m.runID)
	for _, id := range []string{"order-2", "order-3", "order-4"} {
		if err := give(id); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if reply, err := m.stage("drop", "order-3"); err != nil {
		t.Fatalf("taking order-3 back: %q, %v", reply, err)
	}

	writer := service.runWriter(m.runID)
	writer.mu.Lock()
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-worker.Handle.Done()
	if receipt, ok := worker.Handle.LaunchReceipt(); ok {
		_ = host.Stop(receipt.Process)
	}
	last := make(chan error, 1)
	go func() { last <- give("order-5") }() // it waits for the same writer as the result
	writer.mu.Unlock()
	if got := manualAnswer(t, "build of "+first, built); !strings.Contains(got, "Build finished") || !strings.HasSuffix(got, "|<nil>") {
		t.Errorf("the build says %q", got)
	}
	if err := <-last; err != nil {
		t.Errorf("order-5: %v", err)
	}

	if task := m.task(first); task.State != marshal.HandedIn || task.ResultCommit == "" {
		t.Errorf("%s = %s with result %q, want its finished work", first, task.State, task.ResultCommit)
	}
	for _, id := range []string{"order-2", "order-4", "order-5"} {
		if task := m.task(id); task.State != marshal.Queued || task.ResultCommit != "" {
			t.Errorf("%s = %s", id, task.State)
		}
	}
	run, err := service.Snapshot(ctx, m.runID)
	if err != nil {
		t.Fatal(err)
	}
	if i := taskIndex(run, "order-3"); i >= 0 && run.Tasks[i].State != marshal.Cancelled {
		t.Errorf("order-3 came back as %s", run.Tasks[i].State)
	}
}
