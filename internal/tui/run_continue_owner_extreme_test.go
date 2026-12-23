//go:build !governed

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A run that stands at a safety decision is the owner's to continue. Marshal
// itself, after a limit or a restart, is refused before anything reaches the
// host, also when the host is in this process; the owner's word goes through
// with the owner's authority.
func TestAutomaticResumeStopsAtASafetyDecision(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "safety-continue")
	run := marshal.Run{State: marshal.AwaitingUser, Pause: &marshal.Pause{Kind: marshal.SafetyDecisionKind, Code: marshal.CodeSafetyProviderLimit, TaskID: "docs"},
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Returned}}}
	seedMarshalRunForReceiptTest(t, w, "RUN-safety", run)
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	client := &authorityClient{owner: make(chan bool, 1), byItself: make(chan bool, 1)}
	w.executionHost, w.executionClient = host, client

	if _, err := w.marshalResume(withAutomaticProposalContext(t.Context())); err == nil || !strings.Contains(err.Error(), "waiting for the owner's safety decision") {
		t.Fatalf("an automatic resume: %v", err)
	}
	select {
	case <-client.owner:
		t.Fatal("the automatic resume reached the host")
	default:
	}
	if _, err := w.marshalResume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !<-client.owner {
		t.Fatal("the owner's Continue reached the host without the owner")
	}
}
