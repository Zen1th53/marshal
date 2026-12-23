package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

type authorityClient struct {
	control.Client
	owner    chan bool
	byItself chan bool
	service  *app.MarshalService // set: what the host makes of the caller's authority
}

func (*authorityClient) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, model.ErrNotFound
}

func (c *authorityClient) Submit(ctx context.Context, command control.Command) (control.Receipt, error) {
	resume, _ := command.Operation.(control.MarshalResume)
	if c.service != nil && resume.ByItself {
		own, err := c.service.ContinueByItself(ctx, command.TargetID)
		if err != nil {
			return control.Receipt{}, err
		}
		ctx = own
	}
	_, ok := auth.LocalFromContext(ctx)
	c.owner <- ok
	c.byItself <- resume.ByItself
	return control.Receipt{RequestID: command.RequestID, State: control.Accepted}, nil
}

// Every step Marshal starts by itself reaches the host marked as such, and the
// host then runs it without the owner, whatever its caller's context carried.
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
		"the Marshal approved a merge": {marshal.Run{State: marshal.AwaitingUser, Pause: &marshal.Pause{Code: marshal.CodeMergeFailed, ResumeState: marshal.Merging}, Tasks: []marshal.Task{accepted}}, func(t *testing.T, w *Workspace, _ *app.MarshalService, revision int64) {
			// The question the runtime asks, answered as the Marshal's own answer is.
			req := permission.Request{RunID: runID, Who: "MARSHAL runtime", Kind: "marshal-command", TaskID: app.ReservedMergePurpose("docs", accepted.ResultCommit, revision)}
			if err := w.decidePermission(t.Context(), req, true, "marshal"); err != nil {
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
			client := &authorityClient{owner: make(chan bool, 1), byItself: make(chan bool, 1), service: service}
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

// In Auto too the owner's words in chat order the fix of a refused final check,
// under the owner. The same command from the Marshal is refused.
func TestOwnerOrdersTheFinalCheckFixInAuto(t *testing.T) {
	const runID = "RUN-final-fix"
	w, _ := receiptTestWorkspace(t, "final-fix")
	run := marshal.Run{State: marshal.AwaitingUser, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Merged}},
		Pause: &marshal.Pause{Code: marshal.CodeVerificationFailed, ResumeState: marshal.Verifying, NoticeID: "notice", RefusedPoints: []string{"the file is missing"}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	seedMarshalRunForReceiptTest(t, w, runID, run)
	order, err := w.prepareChatOrder(t.Context(), marshal.FinalFixOrder)
	if err != nil || order == nil {
		t.Fatalf("the owner's words did not order the fix: %v", err)
	}
	// This run has no stored plan, so the fix ends there: after the question
	// whether the owner ordered it.
	if _, err := order(); err == nil || errors.Is(err, authz.ErrDenied) || errors.Is(err, model.ErrUnauthorized) {
		t.Fatalf("the owner's order was not taken as the owner's: %v", err)
	} else {
		t.Log(err)
	}
	if _, err := w.marshalAmend(withAutomaticProposalContext(t.Context()), marshal.FinalFixOrder); err == nil || err.Error() != "the owner can order the fix in chat" {
		t.Fatalf("the Marshal ordered the owner's final check fix: %v", err)
	}
}
