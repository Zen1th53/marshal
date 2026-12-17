package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/events"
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
	home := t.TempDir()
	t.Setenv("HOME", home)
	settings := marshal.DefaultSettings()
	settings.WorkerTestCommand = `"~/vmtest tool" --local`
	if command, instruction := manualWorkerTestInstruction(settings); command != "" || instruction != "" {
		t.Fatal("Auto used the Manual test command")
	}
	req := launchWithWorkerTestCommand(t, settings)
	instruction := `Run tests with: "` + home + `/vmtest tool" --local <package> <test-regex>`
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

func TestManualAgyRebuildKeepsWorkerTestCommandPermission(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("worker test permissions require the default edition")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, r, service := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	settings.WorkerTestCommand = "~/vmtest --local"
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}

	// Capture the settings at the CLI boundary. The first worker leaves the
	// checkout untouched and the rebuild completes the original task.
	captureDir := t.TempDir()
	binary := filepath.Join(captureDir, "agy")
	const script = `#!/bin/sh
set -e
capture_dir=${0%/*}
capture_file="$capture_dir/first.json"
if [ -f "$capture_file" ]; then
    capture_file="$capture_dir/second.json"
    printf 'created\n' > order-1.txt
fi
while [ "$#" -gt 1 ]; do
    if [ "$1" = --settings ]; then
        printf '%s\n' "$2" > "$capture_file"
        exit 0
    fi
    shift
done
exit 23
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	strongFixtureProviders(t, r, service, "agy")
	service.Drivers = map[string]driver.Driver{"agy": driver.Agy(binary)}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-worker-test", IdempotencyKey: "agy-rebuild"}
	order, err := r.ManualOrder(ctx, service, envelope, "", "agy-rebuild", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	// A build with no changes reports its failed check first when the check
	// ran (manualBuildFailureReason, d3a619b8 v0.8.12 "the reason you can act on").
	if _, err := r.ManualRunStage(ctx, service, order.RunID, order.Revision, "build", order.TaskID); err == nil || !(strings.Contains(err.Error(), "stopped without changes") || strings.Contains(err.Error(), "check failed")) {
		t.Fatalf("first build should stop without changes, got %v", err)
	}
	record, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if task := record.Value.Tasks[0]; task.State != marshal.Returned || taskReturns(task) != 1 {
		t.Fatalf("first build state = %s, returns = %d", task.State, taskReturns(task))
	}
	if _, err := r.ManualRunStage(ctx, service, order.RunID, record.Revision, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{"first.json", "second.json"} {
		raw, err := os.ReadFile(filepath.Join(captureDir, file))
		if err != nil {
			t.Fatal(err)
		}
		var session struct{ Permissions struct{ Allow []string } }
		if err := json.Unmarshal(raw, &session); err != nil {
			t.Fatal(err)
		}
		for _, command := range []string{filepath.Join(home, "vmtest") + " --local", "~/vmtest --local", "$HOME/vmtest --local"} {
			if rule := "command(" + command + " *)"; !slices.Contains(session.Permissions.Allow, rule) {
				t.Errorf("%s is missing %q from agy permissions.allow", file, rule)
			}
		}
	}
}

func TestWorkerTestCommandManualPersistence(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("native Manual build only; governed launch is covered by TestWorkerTestCommandBrief")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, r, service := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	settings.WorkerTestCommand = `"` + home + `/vmtest tool" --paths=/opt/bin:` + home + `/bin --email-address=fixture-address --token=fixture-token`
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}

	// Act as the CLI and require the unmasked command in the actual prompt.
	binary := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" | grep -Fx -- 'Run tests with: " +
		settings.WorkerTestCommand + " <package> <test-regex>' >/dev/null || exit 23\n" +
		"printf 'created\\n' > order-1.txt\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	service.Drivers["worker"] = driver.Claude(binary)
	service.ProjectContext = func(context.Context, string, string) (string, error) {
		return "Expanded context fixture.", nil
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-worker-test", IdempotencyKey: "worker-test"}
	order, err := r.ManualOrder(ctx, service, envelope, "", "worker-test", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	noPrivateValue := func(label string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{home + "/vmtest", home + "/bin", "fixture-address", "fixture-token"} {
			if strings.Contains(string(data), private) {
				t.Errorf("%s retained a private command fragment", label)
			}
		}
	}
	record, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	noPrivateValue("run before build", record.Value)
	if _, err := r.ManualRunStage(ctx, service, order.RunID, order.Revision, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	handIn, err := r.Store().GetMarshalHandIn(ctx, order.RunID, order.TaskID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(handIn.Value.RuntimeObserved) == 0 || handIn.Value.RuntimeObserved[0].ExitCode != 0 || len(handIn.Value.FilesTouched) != 1 {
		t.Fatal("native worker did not receive its real test instruction and complete")
	}
	noPrivateValue("native hand-in", handIn.Value)

	history, err := r.Store().MarshalDecisions(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range history {
		if event.Type != events.EventTypeMarshalTaskDispatched {
			continue
		}
		full, err := service.fullMarshalEvent(event)
		if err != nil {
			t.Fatal(err)
		}
		const display = `"~/vmtest tool" --paths=/opt/bin:~/bin --email-address=[redacted] --token=[redacted]`
		brief, _ := full.Data["brief"].(string)
		if !strings.Contains(brief, display) || !strings.Contains(brief, "Expanded context fixture.") {
			t.Error("durable dispatch brief missed the masked instruction or expanded context")
		}
		noPrivateValue("durable dispatch brief", full.Data)
		return
	}
	t.Fatal("durable dispatch event is missing")
}
