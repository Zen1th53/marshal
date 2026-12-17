package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type mutationClient struct {
	control.Client
	command   control.Command
	receipt   control.Receipt
	err       error
	submitted chan control.Command
}

func (c *mutationClient) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, model.ErrNotFound
}

func (c *mutationClient) Submit(_ context.Context, command control.Command) (control.Receipt, error) {
	c.command = command
	if c.submitted != nil {
		c.submitted <- command
	}
	return c.receipt, c.err
}

func TestDetachedStartsDoNotComposeLocalProviders(t *testing.T) {
	for _, planning := range []bool{true, false} {
		t.Run(map[bool]string{true: "plan", false: "use-plan"}[planning], func(t *testing.T) {
			w, runtime := receiptTestWorkspace(t, "detached-start")
			w.AttachControlSource(&ControlSource{})
			// This provider cannot be wired locally. A detached client must let
			// the host choose its provider rather than consulting terminal state.
			w.marshalSession().provider = "unavailable-provider"
			refused := errors.New("host unavailable")
			client := &mutationClient{err: refused, submitted: make(chan control.Command, 1)}
			w.executionClient = client
			if planning && editionExtreme {
				// Since v0.9.0 the default edition plans a goal in the
				// Marshal chat (startAutoGoalPlanning), not as a host
				// MarshalPlan command: the goal never reaches the host, and
				// the unusable chat provider is refused here.
				if _, err := w.marshalStart(t.Context(), "build the tool"); err == nil {
					t.Fatal("a goal started planning with a provider that cannot run")
				}
				select {
				case command := <-client.submitted:
					t.Fatalf("default-edition planning went to the host: %+v", command)
				default:
				}
				return
			}
			if planning {
				if _, err := w.marshalStart(t.Context(), "build the tool"); err != nil {
					t.Fatal(err)
				}
			} else if _, err := w.marshalUsePlan(t.Context()); !errors.Is(err, refused) {
				t.Fatalf("host refusal lost: %v", err)
			}
			select {
			case command := <-client.submitted:
				if command.ProjectID != runtime.ProjectIdentity() || command.SessionID != w.sessionID || command.TargetID == "" || command.RequestID == "" || command.RequestID != command.IdempotencyKey {
					t.Fatalf("start binding lost: %+v", command)
				}
				if planning {
					if op, ok := command.Operation.(control.MarshalPlan); !ok || op.Goal != "build the tool" {
						t.Fatalf("planning command lost: %+v", command)
					}
				} else if _, ok := command.Operation.(control.MarshalUsePlan); !ok {
					t.Fatalf("start command lost: %+v", command)
				}
				if _, err := w.store.GetMarshalRun(t.Context(), w.projectID, command.TargetID); !errors.Is(err, model.ErrNotFound) {
					t.Fatalf("refused start created local run: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("detached start never reached host")
			}
		})
	}
}

func TestDetachedServiceReadsDoNotSelectProvider(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "detached-service")
	w.executionClient = &mutationClient{}
	before := loadDefaultProvider(w.providerRoot())
	service, provider, _, err := w.marshalService(t.Context(), "stored-run")
	if err != nil || service == nil || service.Store != runtime.Store() || service.Model != nil || len(service.Drivers) != 0 || provider != "" {
		t.Fatalf("detached view composed an execution service: %p %q %v", service, provider, err)
	}
	if after := loadDefaultProvider(w.providerRoot()); after != before {
		t.Fatalf("detached read saved provider: %q -> %q", before, after)
	}
}

func TestHostMutationsDoNotFallBackToLocalServices(t *testing.T) {
	e := app.CommandEnvelope{ProjectID: "project", SessionID: "run", TargetID: "task", ExpectedVersion: 7, IdempotencyKey: "request"}
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w := &Workspace{executionClient: client}
	input := app.RunCommandInput{Operation: "retry", TaskID: "task", TaskDigest: "attempt", FreshSession: true}
	// Nil local services make a fallback observable as a panic.
	if _, err := w.submitMarshalRunAction(nil, t.Context(), e, input); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	want := control.Command{RequestID: "request", IdempotencyKey: "request", ProjectID: "project", SessionID: "run", TargetID: "task", ExpectedRevision: 7, Operation: control.MarshalRunAction{Action: "retry", TaskID: "task", TaskDigest: "attempt", FreshSession: true}}
	if client.command != want {
		t.Fatalf("lost request binding: %+v", client.command)
	}
	a := &runtimeControlAuthority{mutationClient: client}
	decision := app.ApprovalDecision{Envelope: e, Digest: "approval", Approve: true, Reason: "reviewed"}
	if _, err := a.submitApprovalDecision(t.Context(), decision); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	want.Operation = control.ApprovalDecide{Digest: "approval", Approve: true, Reason: "reviewed"}
	if client.command != want {
		t.Fatalf("lost decision binding: %+v", client.command)
	}
	client.err = nil
	client.receipt = control.Receipt{RunCommand: marshal.RunCommand{ID: "request", State: "queued"}}
	got, err := w.submitMarshalRunAction(nil, t.Context(), e, input)
	if err != nil || got != client.receipt.RunCommand {
		t.Fatalf("lost writer receipt: %+v %v", got, err)
	}
}

func TestHostRetryAppliesThroughDurableWriter(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "host-retry")
	service, _ := seedMarshalRunForReceiptTest(t, w, "retry-run", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "retry", Worker: "codex", State: marshal.Returned}}})
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.executionHost, w.executionClient = host, host
	if _, err := w.cmd.handleMarshal(t.Context(), []string{"retry", "retry", "fresh"}); err != nil {
		t.Fatal(err)
	}
	run, err := service.Snapshot(t.Context(), "retry-run")
	if err != nil || len(run.Commands) != 1 || run.Commands[0].State != "applied" || run.Tasks[0].FreshSessionRetries != 1 {
		t.Fatalf("writer result: %+v %v", run, err)
	}
	if receipt, err := host.Receipt(t.Context(), run.Commands[0].ID); err != nil || receipt.RunCommand != run.Commands[0] {
		t.Fatalf("host receipt: %+v %v", receipt, err)
	}
}

func TestHostStopRefusalDoesNotCancelLocalOperation(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "host-stop-refusal")
	client := &mutationClient{err: errors.New("host unavailable")}
	w.executionClient = client
	m := w.marshalSession()
	cancelled := false
	m.runID = "host-run"
	m.cancel = func() { cancelled = true }
	message := w.marshalStop()
	if cancelled || client.command.TargetID != "host-run" || message != "Could not stop: host unavailable" {
		t.Fatalf("host refusal reached local cancellation: cancelled=%v command=%+v message=%q", cancelled, client.command, message)
	}
	m.cancel = nil
}

func TestDetachedExecutionUsesHostClient(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "detached-execution")
	client := &mutationClient{}
	w.executionClient = client
	// A nil service would panic if execution fell back to the local writer.
	w.marshalExecute(t.Context(), w.marshalSession(), "", nil, "host-run", "codex")
	if _, ok := client.command.Operation.(control.MarshalExecute); !ok || client.command.TargetID != "host-run" {
		t.Fatalf("execution bypassed host: %+v", client.command)
	}
}

type mutationTransport struct {
	chattransport.Transport
	sends, decisions int
}

func (tr *mutationTransport) Send(context.Context, chattransport.Turn) error { tr.sends++; return nil }
func (tr *mutationTransport) Decide(context.Context, chattransport.PermissionAsk, chattransport.Decision) error {
	tr.decisions++
	return nil
}

func TestDetachedChatDoesNotFallBackToLocalTransport(t *testing.T) {
	w := &Workspace{executionClient: &mutationClient{}}
	tr := &mutationTransport{}
	w.chat.tr = tr
	if err := w.sendNativeTurn(t.Context(), tr, chattransport.Turn{ID: "turn", Text: "continue"}); err == nil {
		t.Fatal("unbound host send succeeded")
	}
	if err := w.sendNativeDecision(t.Context(), tr, chattransport.PermissionAsk{}, chattransport.Decision{}); err == nil {
		t.Fatal("unbound host decision succeeded")
	}
	if tr.sends != 0 || tr.decisions != 0 {
		t.Fatalf("local transport used: sends=%d decisions=%d", tr.sends, tr.decisions)
	}
}

func TestHostPlanApprovalNeverUsesLocalApprover(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "host-plan-approval")
	_, _ = seedMarshalRunForReceiptTest(t, w, "host-plan", marshal.Run{State: marshal.Drafting})
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w.executionClient = client
	reviewed := app.PlanApprovalSnapshot{PackDigest: "reviewed-plan", TargetRef: "refs/heads/main", Revision: 3}
	if _, err := w.marshalApproveReviewed(t.Context(), &reviewed); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	op, ok := client.command.Operation.(control.MarshalApprove)
	if !ok || op.Reviewed != reviewed || client.command.TargetID != "host-plan" {
		t.Fatalf("review binding lost: %+v", client.command)
	}
	m := w.marshalSession()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.approving || m.busy || len(m.approvals) != 0 {
		t.Fatal("host refusal created terminal approval authority")
	}
}

func TestHostPendingAmendmentApprovalFailsClosed(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "host-amendment")
	_, _ = seedMarshalRunForReceiptTest(t, w, "host-amendment", marshal.Run{State: marshal.Drafting})
	client := &mutationClient{}
	w.executionClient = client
	m := w.marshalSession()
	m.pending = &marshalAmendment{reason: "pending review"}
	if _, err := w.marshalApproveReviewed(t.Context(), &app.PlanApprovalSnapshot{PackDigest: "reviewed"}); err == nil {
		t.Fatal("pending amendment reached terminal mutation path")
	}
	if client.command.Operation != nil || m.pending == nil {
		t.Fatal("refused amendment was submitted or discarded")
	}
}

func TestHostUsePlanDoesNotBindLocallyOnRefusal(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "host-use-plan")
	_, _ = seedMarshalRunForReceiptTest(t, w, "existing-run", marshal.Run{State: marshal.Drafting})
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w.executionClient = client
	// No approved canonical plan exists. Local binding would fail before Submit.
	if _, err := w.marshalUsePlan(t.Context()); !errors.Is(err, refused) {
		t.Fatalf("start bypassed host: %v", err)
	}
	if _, ok := client.command.Operation.(control.MarshalUsePlan); !ok || client.command.TargetID == "" {
		t.Fatalf("start command missing: %+v", client.command)
	}
	if _, err := w.store.GetMarshalRun(t.Context(), w.projectID, client.command.TargetID); err == nil {
		t.Fatal("refused host start persisted a local run")
	}
}

func TestHostCloseRefusalDoesNotDeliverLocally(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "host-close-refusal")
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	service, _ := seedMarshalRunForReceiptTest(t, w, "close-run", marshal.Run{Settings: settings, State: marshal.Verifying})
	before, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, "close-run")
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w.executionClient = client
	if _, err := w.marshalClose(t.Context()); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if _, ok := client.command.Operation.(control.MarshalClose); !ok || client.command.ExpectedRevision != before.Revision || client.command.TargetID != "close-run" {
		t.Fatalf("lost close binding: %+v", client.command)
	}
	after, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, "close-run")
	if err != nil || after.Revision != before.Revision {
		t.Fatalf("refused close mutated run: %+v %v", after, err)
	}
}

func TestHostAmendmentRefusesBeforeLocalComposition(t *testing.T) {
	w := &Workspace{executionClient: &mutationClient{}}
	if _, err := w.marshalAmend(t.Context(), "change scope"); err == nil {
		t.Fatal("unsupported host amendment was admitted")
	}
	if _, err := w.defaultChangeAmend(t.Context(), "change scope"); err == nil {
		t.Fatal("unsupported Board amendment was admitted")
	}
	if _, err := w.runAmend(t.Context(), nil, nil, "run", "provider", "change scope"); err == nil {
		t.Fatal("unsupported internal amendment was admitted")
	}
}

func TestHostStandingDeliverySubmitsWithoutLocalFallback(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "delivery-refusal")
	m := w.marshalSession()
	m.service, m.runID = rt.Marshal(), "delivery-run"
	run := marshal.Run{PlanID: "plan", PlanVersion: 2, State: marshal.Approved, ApprovalScopeDigest: "displayed-scope", Repository: "repository", BaseCommit: "base", TargetRef: "refs/heads/main", Settings: marshal.DefaultSettings()}
	run.Settings.WorkMode = marshal.WorkModeManual
	if _, err := m.service.Store.SetMarshalRun(t.Context(), rt.ProjectID(), m.runID, run, 0); err != nil {
		t.Fatal(err)
	}
	client := &mutationClient{err: errors.New("host unavailable")}
	w.executionClient = client
	if err := w.queueMarshalRunProposal(marshalProposal{action: "deliver"}); err != nil {
		t.Fatal(err)
	}
	batch := w.permissions.queue.Take(false)
	if len(batch) != 1 {
		t.Fatalf("delivery confirmation: %v", batch)
	}
	if err := w.applyMarshalProposal(t.Context(), batch[0]); err == nil {
		t.Fatal("refused delivery authorization was admitted")
	}
	op, ok := client.command.Operation.(control.MarshalAuthorizeDelivery)
	if !ok || op.Digest != run.ApprovalScopeDigest || client.command.ExpectedRevision <= 0 || client.command.TargetID != m.runID {
		t.Fatalf("lost delivery binding: %+v", client.command)
	}
	after, err := m.service.Snapshot(t.Context(), m.runID)
	if err != nil || after.CloseAuthorization != nil || after.State != marshal.Approved {
		t.Fatalf("local delivery authorization changed: %+v %v", after, err)
	}
}

func TestHostAmendmentRefusalPreservesBinding(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "amend-refusal")
	service, _ := seedMarshalRunForReceiptTest(t, w, "amend-run", marshal.Run{State: marshal.Approved})
	before, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, "amend-run")
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w.executionClient = client
	if _, err := w.marshalAmend(t.Context(), "a clarify scope"); !errors.Is(err, refused) {
		t.Fatalf("amend refusal: %v", err)
	}
	op, ok := client.command.Operation.(control.MarshalAmend)
	if !ok || op.Reason != "a clarify scope" || client.command.TargetID != "amend-run" || client.command.ExpectedRevision != before.Revision || client.command.ProjectID != rt.ProjectIdentity() {
		t.Fatalf("lost amendment binding: %+v", client.command)
	}
	after, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, "amend-run")
	if err != nil || after.Revision != before.Revision {
		t.Fatalf("refused amendment changed state: %+v %v", after, err)
	}
}

type amendmentPreviewClient struct {
	mutationClient
	snapshot control.Snapshot
}

func (c *amendmentPreviewClient) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return c.snapshot, nil
}

func TestReattachedAmendmentDecisionsUseHostPreview(t *testing.T) {
	for _, approve := range []bool{true, false} {
		t.Run(map[bool]string{true: "approve", false: "deny"}[approve], func(t *testing.T) {
			w, runtime := receiptTestWorkspace(t, "amend-review")
			client := &amendmentPreviewClient{snapshot: control.Snapshot{MarshalExecution: control.MarshalExecutionState{RunID: "stored-run", PendingAmendment: &control.PendingAmendment{Digest: "reviewed", Revision: 7, CurrentRevision: 7}}}}
			w.executionClient = client
			// Reattachment has no terminal-owned pending draft or service.
			if approve {
				if _, err := w.marshalAmendApprove(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else if _, err := w.marshalAmendDeny(); err != nil {
				t.Fatal(err)
			}
			got := client.command
			if got.ProjectID != runtime.ProjectIdentity() || got.TargetID != "stored-run" || got.ExpectedRevision != 7 || got.RequestID == "" || got.RequestID != got.IdempotencyKey || got.Operation != (control.MarshalAmendDecide{Digest: "reviewed", Approve: approve}) {
				t.Fatalf("decision binding: %+v", got)
			}
			refused := errors.New("host unavailable")
			client.err = refused
			if _, err := w.marshalHostAmendDecision(t.Context(), approve); !errors.Is(err, refused) {
				t.Fatalf("host refusal lost: %v", err)
			}
			client.err = nil
			client.snapshot.MarshalExecution.PendingAmendment = nil
			client.command = control.Command{}
			if _, err := w.marshalHostAmendDecision(t.Context(), approve); err == nil || client.command.RequestID != "" {
				t.Fatal("decision submitted without a host preview")
			}
		})
	}
}
