package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

type hostTestModel struct{ draft app.MarshalDraft }

func (m hostTestModel) Draft(context.Context, string) (app.MarshalDraft, error) { return m.draft, nil }
func (m hostTestModel) Amend(context.Context, marshal.Run, string) (app.MarshalDraft, error) {
	return m.draft, nil
}
func (hostTestModel) Review(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, error) {
	return marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "marshal"}, nil
}

func TestWorkspaceRecreationKeepsHostExecution(t *testing.T) {
	ctx := context.Background()
	repo := testgit.New(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	h, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(ctx)
	tasks := []plan.Task{{ID: "a", Title: "write a.txt", Paths: []string{"a.txt"}, Criteria: []string{"file exists"}, Mutating: true, Weight: 1}}
	graph, err := plan.BuildGraph(tasks)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-host-test", ProjectID: projectid.ID(rt.AdmittedProjectIdentity()), Goal: plan.GoalBinding{GoalID: "GOAL-host-test", Revision: 1}, Version: 1, State: plan.StateReady, Mode: plan.ModeStandard, ConstitutionVersion: constitution.Current, Tasks: tasks, Checks: map[string][]string{"a": {"test -f a.txt"}}, Graph: graph}
	worktreeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	service := &app.MarshalService{Store: rt.Store(), ProjectID: rt.Marshal().ProjectID, Repository: repo.Path(), Worktrees: filepath.Join(worktreeRoot, "worktrees"), ModelProvider: "test", Reviewer: "marshal",
		Model:         hostTestModel{app.MarshalDraft{Plan: p, Tasks: []marshal.Task{{PlanTaskID: "a", Worker: "worker", Mode: marshal.Governed, Files: []string{"a.txt"}, Criteria: []string{"file exists"}, Checks: []marshal.Check{{Command: "test -f a.txt", Criteria: []string{"file exists"}}}}}}},
		ApprovalActor: func(context.Context, string, string) (string, error) { return "user", nil },
		GateState: func(context.Context, string, string) (constitution.RuntimeState, error) {
			return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
		},
		// Since v0.9.14 each task check runs once before the plan is
		// published; a governed task's check needs the governed runner.
		GovernedCheck: hostFixtureCheck,
		Drivers: map[string]driver.Driver{"worker": driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			calls.Add(1)
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done\n"), 0600)
		}}},
	}
	if _, err := service.StartPlanning(ctx, "run-host-test", "write a file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Approve(ctx, "run-host-test"); err != nil {
		t.Fatal(err)
	}
	newClient := func() *Workspace {
		w := NewWorkspace(rt.Store(), rt.ProjectID(), "host-test-session")
		w.workDir = repo.Path()
		w.AttachRuntime(rt, rt.AdmittedProjectIdentity())
		w.AttachExecutionHost(h)
		return w
	}
	first := newClient()
	first.wrapServiceDriversForTmux(service)
	first.marshalExecute(ctx, first.marshalSession(), "", service, "run-host-test", "test")
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		snapshot, _ := h.Snapshot(ctx, control.MarshalExecution{ID: "run-host-test"})
		t.Fatalf("worker did not start: %s", snapshot.MarshalExecution.Error)
	}
	before, err := service.Snapshot(ctx, "run-host-test")
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	second := newClient()
	defer second.Close()
	// Re-admission through a replacement client must attach to the same run.
	second.marshalExecute(ctx, second.marshalSession(), "", service, "run-host-test", "test")
	during, err := service.Snapshot(ctx, "run-host-test")
	if err != nil {
		t.Fatal(err)
	}
	if before.ExecutionID == "" || before.ExecutionID != during.ExecutionID {
		t.Fatal("workspace recreation replaced execution")
	}
	close(release)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := h.Snapshot(ctx, control.MarshalExecution{ID: "run-host-test"})
		if err == nil && !snap.MarshalExecution.Running {
			saved, err := service.Snapshot(ctx, "run-host-test")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved, snap.MarshalExecution.Run) {
				t.Fatal("final saved run differs from host observation")
			}
			if calls.Load() != 1 || saved.ExecutionID != before.ExecutionID {
				t.Fatalf("dispatches=%d execution=%s", calls.Load(), saved.ExecutionID)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("execution did not finish after recreation")
}

func TestClientAttachmentPreservesHostRecoveryIdentity(t *testing.T) {
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	owner, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	client, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{ClientOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	const session = "host-recovery-session"
	app.RecordSessionLiveness(repo.Path(), session)
	defer app.ClearSessionLiveness(repo.Path(), session)
	marker := statepath.Path(repo.Path(), "recovery", session+".pid")
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	workspace := NewWorkspace(client.Store(), client.ProjectID(), session)
	workspace.AttachRuntime(client, client.AdmittedProjectIdentity())
	workspace.Close()
	after, err := os.ReadFile(marker)
	if err != nil || string(after) != string(before) {
		t.Fatalf("client detach changed host recovery identity: %q %v", after, err)
	}
}

// hostFixtureCheck runs a governed task check in its checkout with the
// ordinary shell, as the app package's fixture runner does.
func hostFixtureCheck(ctx context.Context, _, _, _, dir, command string) marshal.CommandRecord {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		code = -1
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
	}
	return marshal.CommandRecord{Command: command, ExitCode: code, Output: string(out)}
}
