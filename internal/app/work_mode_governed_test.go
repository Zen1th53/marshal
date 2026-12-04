//go:build governed

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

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
