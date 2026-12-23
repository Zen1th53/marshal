//go:build !governed

package tui

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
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

// The host in this process reviews and delivers a continued run under the
// authority the command brings. Continue on the Web Board used to bring none,
// so the worker built and its hand-in was refused.
func TestRunContinuedInThisProcessKeepsTheOwner(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "web-continue")
	run := marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Returned}}}
	seedMarshalRunForReceiptTest(t, w, "RUN-web-continue", run)
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	client := &authorityClient{owner: make(chan bool, 1), byItself: make(chan bool, 1)}
	w.executionHost, w.executionClient = host, client

	if _, err := w.marshalResume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !<-client.owner || <-client.byItself {
		t.Fatal("Continue reached the host without the owner")
	}
	// Nobody presses a key for the two below.
	if _, err := w.marshalResume(withAutomaticProposalContext(t.Context())); err != nil {
		t.Fatal(err)
	}
	if <-client.owner || !<-client.byItself {
		t.Fatal("a resume Marshal started by itself carried the owner")
	}
	w.retryStalledTask("RUN-web-continue", control.MarshalResume{StalledTask: "docs", StalledAttempt: 1})
	if <-client.owner || !<-client.byItself {
		t.Fatal("the retry of a stalled task carried the owner")
	}
	// An agent's proposal does not answer the owner's refused final check.
	if _, err := w.marshalAmend(withAutomaticProposalContext(t.Context()), marshal.FinalFixOrder); err == nil || err.Error() != "the owner can order the fix in chat" {
		t.Fatalf("an agent ordered the owner's final check fix: %v", err)
	}
}
