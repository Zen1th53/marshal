//go:build governed

package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestStandaloneWorkerSetupFailureFinishesRun(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	worker := newFakeCodexAdapter()
	rt, err := OpenWithOptions(ctx, root, Options{Adapters: map[string]adapter.Adapter{"codex": worker}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	agent, err := rt.RegisterAgent(ctx, RegisterAgentRequest{Name: "worker", Role: model.RoleDeveloper, ModelProvider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	task := model.Task{ID: "TASK-setup-failure", Title: "Write documentation", Status: model.TaskReady, Risk: model.R1}
	if _, err := rt.ImportTasks(ctx, []model.Task{task}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", rt.layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Inject an opaque value into the lease parsing error raised during MCP setup.
	const opaqueValue = "fixture-value"
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_worker_setup AFTER INSERT ON worker_runs BEGIN
		UPDATE leases SET expires_at = '`+opaqueValue+`' WHERE session_id = NEW.session_id AND status = 'active';
	END`); err != nil {
		t.Fatal(err)
	}
	_, runErr := rt.Run(ctx, RunRequest{TaskID: task.ID, AgentID: agent.ID, Adapter: "codex"})
	if runErr == nil || !strings.Contains(runErr.Error(), opaqueValue) || worker.runs != 0 {
		t.Fatalf("Run error = %v, adapter runs = %d", runErr, worker.runs)
	}
	runs, err := rt.Store().WorkerRunsByAdapter(ctx, "codex", 2)
	if err != nil || len(runs) != 1 || runs[0].TaskID != task.ID || runs[0].Status != "failed" || runs[0].EndedAt == nil {
		t.Fatalf("worker runs = %+v, err = %v", runs, err)
	}
	events, err := rt.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exits := 0
	for _, event := range events {
		if event.Type == "WORKER_EXITED" && event.Data["run_id"] == runs[0].ID {
			exits++
			if event.Data["status"] != "failed" || event.Data["error"] != "worker MCP setup failed" {
				t.Errorf("worker exit data = %+v", event.Data)
			}
		}
	}
	if exits != 1 {
		t.Errorf("worker exits = %d, want 1", exits)
	}
	if _, err := rt.Store().ActiveLease(ctx, task.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("active lease after setup failure = %v", err)
	}
	current, err := rt.Store().GetTask(ctx, task.ID)
	if err != nil || current.Status != model.TaskBlocked {
		t.Errorf("task after setup failure = %s, err = %v", current.Status, err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	if _, _, err := rt.Store().CommitMarshalSettings(ctx, rt.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatalf("settings save after setup failure = %v", err)
	}
}

type workModeWorker struct {
	*fakeGovernedCodexAdapter
	started, release chan struct{}
	err              error
}

func (w *workModeWorker) Run(ctx context.Context, _ adapter.Request) (adapter.Result, error) {
	close(w.started)
	select {
	case <-w.release:
		return adapter.Result{Status: adapter.StatusFailure, ExitCode: 1}, w.err
	case <-ctx.Done():
		return adapter.Result{}, ctx.Err()
	}
}

func TestStandaloneWorkerLocksWorkModeUntilFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("worker failed")
	worker := &workModeWorker{newFakeCodexAdapter(), make(chan struct{}), make(chan struct{}), failure}
	rt, err := OpenWithOptions(ctx, root, Options{Adapters: map[string]adapter.Adapter{"codex": worker}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	agent, err := rt.RegisterAgent(ctx, RegisterAgentRequest{Name: "worker", Role: model.RoleDeveloper, ModelProvider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	task := model.Task{ID: "TASK-standalone", Title: "Write documentation", Status: model.TaskReady, Risk: model.R1}
	if _, err := rt.ImportTasks(ctx, []model.Task{task}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := rt.Run(ctx, RunRequest{TaskID: task.ID, AgentID: agent.ID, Adapter: "codex"})
		done <- err
	}()
	defer cancel()
	select {
	case <-worker.started:
	case err := <-done:
		t.Fatalf("worker exited before starting: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not start")
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	if _, _, err := rt.Store().CommitMarshalSettings(ctx, rt.ProjectID(), settings, 0, "owner"); !errors.Is(err, marshal.ErrWorkModeLocked) {
		t.Errorf("settings save during standalone run = %v", err)
	}
	close(worker.release)
	select {
	case err := <-done:
		if !errors.Is(err, failure) {
			t.Fatalf("worker result = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not exit")
	}
	if _, _, err := rt.Store().CommitMarshalSettings(ctx, rt.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatalf("settings save after standalone worker failure = %v", err)
	}
}
