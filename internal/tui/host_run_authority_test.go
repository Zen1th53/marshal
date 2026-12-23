package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

type authorityClient struct {
	control.Client
	owner    chan bool
	byItself chan bool
}

func (*authorityClient) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, model.ErrNotFound
}

func (c *authorityClient) Submit(ctx context.Context, command control.Command) (control.Receipt, error) {
	_, ok := auth.LocalFromContext(ctx)
	c.owner <- ok
	resume, _ := command.Operation.(control.MarshalResume)
	c.byItself <- resume.ByItself
	return control.Receipt{RequestID: command.RequestID, State: control.Accepted}, nil
}

// Every step Marshal starts by itself reaches the host marked as such and
// without the owner: the host then gives it the run's own authority.
func TestStepsMarshalStartsByItselfDoNotCarryTheOwner(t *testing.T) {
	const runID = "RUN-by-itself"
	auto := marshal.DefaultSettings()
	auto.WorkMode = marshal.WorkModeAuto
	accepted := marshal.Task{PlanTaskID: "docs", State: marshal.Accepted, ResultCommit: "0123456789"}
	for name, c := range map[string]struct {
		run   marshal.Run
		start func(*testing.T, *Workspace, *app.MarshalService, int64)
	}{
		"after a restart": {marshal.Run{State: marshal.Dispatching}, func(t *testing.T, w *Workspace, _ *app.MarshalService, _ int64) {
			w.continueStoredRunAtStart(t.Context())
		}},
		"after a limit": {marshal.Run{State: marshal.AwaitingUser, Pause: &marshal.Pause{Kind: "quota", Code: marshal.CodeProviderLimit, ResumeState: marshal.Dispatching}}, func(t *testing.T, w *Workspace, _ *app.MarshalService, _ int64) {
			w.quotaCard.freeFn = func() bool { return true }
			w.armQuotaResume(t.Context(), time.Time{})
		}},
		"stalled task": {marshal.Run{State: marshal.Dispatching}, func(_ *testing.T, w *Workspace, _ *app.MarshalService, _ int64) {
			w.retryStalledTask(runID, control.MarshalResume{StalledTask: "docs", StalledAttempt: 1})
		}},
		"the Marshal asks to resume": {marshal.Run{State: marshal.Dispatching}, func(t *testing.T, w *Workspace, _ *app.MarshalService, _ int64) {
			if err := w.applyMarshalProposal(t.Context(), queueAutomaticProposalRequest(t, w, marshalProposal{action: "resume"})); err != nil {
				t.Error(err)
			}
		}},
		"the Marshal approved a task": {marshal.Run{State: marshal.AwaitingUser, Pause: &marshal.Pause{Code: marshal.CodeApprovalWait, ResumeState: marshal.Dispatching}}, func(t *testing.T, w *Workspace, s *app.MarshalService, _ int64) {
			w.resumeAfterMarshalApproval(withAutomaticProposalContext(t.Context()), s, runID)
		}},
		"the Marshal approved a merge": {marshal.Run{State: marshal.AwaitingUser, Pause: &marshal.Pause{Code: marshal.CodeMergeFailed, ResumeState: marshal.Merging}, Tasks: []marshal.Task{accepted}}, func(t *testing.T, w *Workspace, _ *app.MarshalService, revision int64) {
			req := permission.Request{Who: "Marshal", Kind: "marshal-command", TaskID: app.ReservedMergePurpose("docs", accepted.ResultCommit, revision)}
			if err := w.applyMarshalProposal(t.Context(), req); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "by-itself")
			c.run.Settings = auto
			if c.run.Tasks == nil {
				c.run.Tasks = []marshal.Task{{PlanTaskID: "docs", State: marshal.Returned}}
			}
			service, revision := seedMarshalRunForReceiptTest(t, w, runID, c.run)
			host, err := app.NewExecutionHost(rt)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
			client := &authorityClient{owner: make(chan bool, 1), byItself: make(chan bool, 1)}
			w.executionHost, w.executionClient = host, client
			c.start(t, w, service, revision)
			select {
			case owner := <-client.owner:
				if owner || !<-client.byItself {
					t.Fatal("it carried the owner")
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("it did not reach the host: %+v", w.noteList())
			}
		})
	}
}
