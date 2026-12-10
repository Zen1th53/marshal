package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func TestWorkerTestCommandDefaultsEmpty(t *testing.T) {
	settings := marshal.DefaultSettings()
	if settings.WorkerTestCommand != "" {
		t.Fatalf("default test command = %q", settings.WorkerTestCommand)
	}
	req := launchWithWorkerTestCommand(t, settings)
	if req.WorkerTestCommand != "" || strings.Contains(req.Brief, "Run tests with:") {
		t.Fatalf("empty setting changed the worker request: %+v", req)
	}
}

func TestWorkerTestCommandBrief(t *testing.T) {
	settings := marshal.DefaultSettings()
	settings.WorkerTestCommand = "/opt/test/vmtest --local"
	if command, instruction := manualWorkerTestInstruction(settings); command != "" || instruction != "" {
		t.Fatal("Auto used the Manual test command")
	}
	req := launchWithWorkerTestCommand(t, settings)
	const instruction = "Run tests with: /opt/test/vmtest --local <package> <test-regex>"
	if !marshal.ManualSafeguardsOptional {
		if req.WorkerTestCommand != "" || strings.Contains(req.Brief, "Run tests with:") {
			t.Fatalf("governed worker received the setting: %+v", req)
		}
		return
	}
	if req.WorkerTestCommand != settings.WorkerTestCommand || !slices.Contains(strings.Split(req.Brief, "\n"), instruction) {
		t.Fatalf("worker did not receive the command and instruction: %+v", req)
	}
}

func launchWithWorkerTestCommand(t *testing.T, settings marshal.Settings) driver.Request {
	t.Helper()
	ctx, r, service := manualOrderRuntime(t)
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	var observed driver.Request
	worker := service.Drivers["worker"].(manualTestWorker)
	run := worker.Run
	worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		observed = req
		return run(ctx, req)
	}
	service.Drivers["worker"] = worker
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-worker-test", IdempotencyKey: "worker-test"}
	order, err := r.ManualOrder(ctx, service, envelope, "", "worker-test", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualRunStage(ctx, service, order.RunID, order.Revision, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	if observed.Task.PlanTaskID != order.TaskID {
		t.Fatalf("worker was not launched for %q", order.TaskID)
	}
	return observed
}
