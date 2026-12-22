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

// twoBuildsAtOnce orders a second task while the first one builds, lets both
// supervised workers exit before either result is collected, and returns the
// two answers. before runs under the run's writer, when both have exited.
func twoBuildsAtOnce(t *testing.T, before func(m manualParallelRun, first, second string)) (m manualParallelRun, first, second, gotFirst, gotSecond string) {
	t.Helper()
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	first, second = order.TaskID, "order-2"
	m = manualParallelRun{t, ctx, r, service, order.RunID}
	dir := t.TempDir()
	host := &launchHost{boot: "boot-1"}
	journal := &crashJournal{FileLaunchJournal: driver.FileLaunchJournal{Dir: filepath.Join(t.TempDir(), "launches")}}
	service.Drivers = map[string]driver.Driver{"codex": &heldWorker{host: host, journal: journal, inner: driver.Native{
		Provider: "codex", Binary: "sh", Parse: func([]byte) []marshal.CommandRecord { return nil },
		Args: func(req driver.Request) []string {
			id := req.Task.PlanTaskID
			return []string{"-c", fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.02; done; echo done > %s.txt", filepath.Join(dir, id), id)}
		}}}}
	service.LaunchSupervisor = &driver.LaunchSupervisor{Journal: journal, Processes: host}

	running := func(id string) MarshalDispatch {
		t.Helper()
		deadline := time.Now().Add(manualParallelStep)
		for {
			if d, ok := service.liveDispatches().Load(service.marshalLiveKey(m.runID, id)); ok {
				run, err := service.Snapshot(ctx, m.runID)
				if err != nil {
					t.Fatal(err)
				}
				j := run.SlotIndex(m.task(id).LaunchKey)
				if _, ok := d.(MarshalDispatch).Handle.LaunchReceipt(); !ok || j < 0 || run.Slots[j].State != marshal.SlotRunning {
					t.Fatalf("%s was launched without a receipt and a slot: %+v", id, run.Slots)
				}
				return d.(MarshalDispatch)
			}
			if time.Now().After(deadline) {
				t.Fatalf("the worker of %s did not start", id)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	builtFirst := m.start("build", first)
	one := running(first)
	waitManualBuildSetup(t, service, m.runID)
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	if added, err := r.ManualOrder(ctx, service, envelope, m.runID, "RUN-order-2", manualOrderFor(second)); err != nil || added.TaskID != second || added.RunID != m.runID {
		t.Fatalf("second order = %+v, %v", added, err)
	}
	builtSecond := m.start("build", second)
	two := running(second)
	waitManualBuildSetup(t, service, m.runID)

	writer := service.runWriter(m.runID)
	writer.mu.Lock()
	for _, build := range []struct {
		id string
		d  MarshalDispatch
	}{{first, one}, {second, two}} {
		if err := os.WriteFile(filepath.Join(dir, build.id), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		<-build.d.Handle.Done()
		if receipt, ok := build.d.Handle.LaunchReceipt(); ok {
			_ = host.Stop(receipt.Process)
		}
		time.Sleep(30 * time.Millisecond) // the first one waits for the writer first
	}
	if before != nil {
		before(m, first, second)
	}
	writer.mu.Unlock()
	return m, first, second, manualAnswer(t, "build of "+first, builtFirst), manualAnswer(t, "build of "+second, builtSecond)
}

func expectTwoBuildsKept(t *testing.T, m manualParallelRun, id, got string) {
	t.Helper()
	if !strings.Contains(got, "Build finished") || !strings.HasSuffix(got, "|<nil>") {
		t.Errorf("build of %s = %q", id, got)
	}
	if task := m.task(id); task.State != marshal.HandedIn || task.ResultCommit == "" {
		t.Errorf("%s = %s with result %q, want its finished work", id, task.State, task.ResultCommit)
	}
}

// An order given while another one builds changes the plan's version. The
// worker that was already running keeps its place, and both results are kept.
func TestTwoSupervisedBuildsThatEndTogetherAreBothKept(t *testing.T) {
	m, first, second, one, two := twoBuildsAtOnce(t, nil)
	expectTwoBuildsKept(t, m, first, one)
	expectTwoBuildsKept(t, m, second, two)
}

// A result that really cannot be matched is held; clearing up after it never
// frees the slot of a neighbour whose finished result is about to be read.
func TestHeldBuildLeavesTheNeighboursResult(t *testing.T) {
	m, _, second, one, two := twoBuildsAtOnce(t, func(m manualParallelRun, first, _ string) {
		run, rev, err := m.service.load(m.ctx, m.runID)
		if err != nil {
			t.Fatal(err)
		}
		run.Slots[run.SlotIndex(run.Tasks[taskIndex(run, first)].LaunchKey)].Attempt = 7
		if err := m.service.save(m.ctx, m.runID, run, rev); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(one, "held for inspection") {
		t.Errorf("the mismatched result was not held: %q", one)
	}
	expectTwoBuildsKept(t, m, second, two)
}
