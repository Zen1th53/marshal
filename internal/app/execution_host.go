package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

// ExecutionHost owns admitted execution until completion or explicit shutdown.
// Clients may discard their subscriptions without changing an admitted run.
// Native transports share the host lifetime.
type ExecutionHost struct {
	ownerQuestionSlot      chan struct{}
	ownerQuestionCancel    context.CancelFunc
	permissionDecisionSlot chan struct{}
	proposalDecisions      map[string]hostProposalDecision
	proposalDecisionCancel context.CancelFunc
	proposalSubmissions    map[*hostProposalSubmission]struct{}
	proposalDispatches     map[string]*hostProposalDispatch
	proposalControl        *LocalControl
	manualPlanning         func(context.Context, control.Command, control.ManualPlanning) (control.ManualPlanningResult, error)
	chatOpener             HostChatOpener
	ownerCommands          HostOwnerCommands
	brokers                HostBrokers
	permissions            map[string]permission.Request
	latest                 string
	recovery               *hostRecovery
	recoveryCancel         context.CancelFunc
	limitRecoveryCancel    context.CancelFunc
	nativeTransport        *NativeTransport
	shutdownErr            error
	manualRequests         hostManualRequests

	queuedOwnerAnswerCancels map[string]context.CancelFunc

	*ControlAdapter
	mu            sync.Mutex
	closed        bool
	services      map[string]*MarshalService
	executions    map[string]*hostExecution
	nativeCancels map[string][]context.CancelFunc
	commands      map[string]control.Command
	receipts      map[string]control.Receipt
	answered      []answeredRequest // the oldest first; see rememberAnsweredLocked
	wg            sync.WaitGroup
	done          chan struct{}
	noticeSink    func(string, string) error
}
type hostExecution struct {
	approval        *control.MarshalApprove
	approvalActor   string
	delivery        *control.MarshalAuthorizeDelivery
	closeRun        bool
	usePlan         *control.MarshalUsePlan
	usePlanRevision int64
	planGoal        string
	amendDecision   *control.MarshalAmendDecide
	amendReason     string
	amendRevision   int64
	resume          bool
	stallRetry      control.MarshalResume
	state           control.MarshalExecutionState
	cancel          context.CancelFunc
}

type hostProposalSubmission struct {
	cancel context.CancelFunc
}

type hostProposalDispatch struct {
	slot  chan struct{}
	users int
}

// BindProposalControl retains trusted composition authority for hosted proposal
// effects. Broker requests cannot mint or replace this authority.
func (h *ExecutionHost) BindProposalControl(local *LocalControl) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return os.ErrClosed
	}
	if local == nil || local.runtime != h.runtime {
		return model.ErrInvalid
	}
	if h.proposalControl == nil {
		h.proposalControl = local
	}
	return nil
}

var _ control.Host = (*ExecutionHost)(nil)

// NewExecutionHost requires the existing kernel lifecycle lock. It does not
// open another runtime, run recovery, or start listeners.
func NewExecutionHost(r *Runtime) (*ExecutionHost, error) {
	if r == nil {
		return nil, model.ErrUnavailable
	}
	r.ownerMu.Lock()
	if r.closed || r.ownerLock == nil {
		r.ownerMu.Unlock()
		return nil, ErrRuntimeOwned
	}
	if r.executionHostActive {
		r.ownerMu.Unlock()
		return nil, model.ErrConflict
	}
	r.executionHostActive = true
	r.ownerMu.Unlock()
	h := &ExecutionHost{permissionDecisionSlot: make(chan struct{}, 1), ownerQuestionSlot: make(chan struct{}, 1), nativeTransport: newHostNativeTransport(r), ControlAdapter: NewControlAdapter(r), services: map[string]*MarshalService{}, executions: map[string]*hostExecution{}, nativeCancels: map[string][]context.CancelFunc{}, commands: map[string]control.Command{}, receipts: map[string]control.Receipt{}, done: make(chan struct{})}
	// The host, not a terminal, takes a run on again after an out-of-limit
	// pause, so a headless host recovers too (limit_recovery_extreme.go).
	h.startLimitRecovery()
	return h, nil
}

// BindMarshal installs composition for future admissions, never replacing the
// service of a running execution. It is not a client or wire operation.
func (h *ExecutionHost) BindMarshal(runID string, service *MarshalService) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return os.ErrClosed
	}
	if e := h.executions[runID]; e != nil && e.state.Running {
		return nil
	}
	if service == nil || service.Store != h.runtime.Store() {
		return model.ErrInvalid
	}
	// A service composed directly over the store still needs the host's
	// delivery queue to publish the owner decision to its Board.
	if service.runtime == nil {
		bound := *service
		bound.ownerDeliveries = &h.runtime.ownerDeliveries
		service = &bound
	}
	h.services[runID] = service
	if h.latest == "" {
		h.latest = runID
	}
	return nil
}

// BindManualPlanning installs the owner Board's planning controller.
func (h *ExecutionHost) BindManualPlanning(run func(context.Context, control.Command, control.ManualPlanning) (control.ManualPlanningResult, error)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.manualPlanning != nil || run == nil {
		return model.ErrUnavailable
	}
	h.manualPlanning = run
	return nil
}

func (h *ExecutionHost) submitManualPlanning(ctx context.Context, c control.Command, op control.ManualPlanning) (control.Receipt, error) {
	requireOwner := h.runtime.requireManualPlanningOwner
	if op.Stage == control.ManualCancelOwnerSequence {
		requireOwner = h.runtime.requireLocalLifecycleOwner
	}
	if _, err := requireOwner(ctx); err != nil {
		return control.Receipt{}, err
	}
	if c.ProjectID != h.runtime.ProjectIdentity() || c.SessionID == "" || c.TargetID == "" ||
		c.ExpectedRevision < 0 || c.RequestID == "" || c.IdempotencyKey == "" {
		return control.Receipt{}, model.ErrInvalid
	}
	h.mu.Lock()
	run := h.manualPlanning
	h.mu.Unlock()
	if run == nil {
		return control.Receipt{}, model.ErrUnavailable
	}
	ctx, done := h.manualRequests.begin(ctx, c.RequestID)
	defer done()
	result, err := run(ctx, c, op)
	if err != nil {
		return control.Receipt{}, err
	}
	if op.Stage == "goal" || op.Stage == "cancel" || c.ExpectedRevision == 0 {
		h.hub.Publish("goal", 0)
	}
	if result.RunID != "" {
		h.hub.Publish(result.RunID, 0)
	}
	return control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, State: control.Completed, ManualPlanning: &result}, nil
}

func (h *ExecutionHost) Submit(ctx context.Context, c control.Command) (control.Receipt, error) {
	switch c.Operation.(type) {
	case control.MarshalAmendDecide, control.MarshalAmend, control.MarshalAuthorizeDelivery, control.MarshalClose, control.MarshalUsePlan, control.MarshalApprove, control.MarshalPlan, control.MarshalExecute, control.MarshalResume, control.MarshalStop:
	default:
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return control.Receipt{}, os.ErrClosed
		}
		h.wg.Add(1)
		h.mu.Unlock()
		defer h.wg.Done()
		if op, ok := c.Operation.(control.ChatDecide); ok {
			return h.submitChatDecision(ctx, c, op)
		}
		if op, ok := c.Operation.(control.ChatSend); ok {
			return h.submitChatSend(ctx, c, op)
		}
		if op, ok := c.Operation.(control.ApprovalDecide); ok {
			return h.submitApprovalDecision(ctx, c, op)
		}
		if op, ok := c.Operation.(control.MarshalRunAction); ok {
			return h.submitRunAction(ctx, c, op)
		}
		if op, ok := c.Operation.(control.ManualPlanning); ok {
			return h.submitManualPlanning(ctx, c, op)
		}
		return h.ControlAdapter.Submit(ctx, c)
	}
	var manualStop *control.MarshalStop
	if op, ok := c.Operation.(control.MarshalStop); ok && op.AttemptID != "" {
		if _, err := h.runtime.requireManualPlanningOwner(ctx); err != nil {
			return control.Receipt{}, err
		}
		if c.ProjectID != h.runtime.ProjectIdentity() {
			return control.Receipt{}, model.ErrInvalid
		}
		manualStop = &op
	}
	actor := ""
	if op, ok := c.Operation.(control.MarshalAmendDecide); ok {
		p, trusted := auth.LocalFromContext(ctx)
		if !trusted || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
			return control.Receipt{}, authz.ErrDenied
		}
		if op.Digest == "" || c.ExpectedRevision <= 0 {
			return control.Receipt{}, model.ErrInvalid
		}
	}
	if op, ok := c.Operation.(control.MarshalAuthorizeDelivery); ok {
		p, trusted := auth.LocalFromContext(ctx)
		if !trusted || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
			return control.Receipt{}, authz.ErrDenied
		}
		if op.Digest == "" || c.ExpectedRevision <= 0 {
			return control.Receipt{}, model.ErrInvalid
		}
		actor = p.ID()
	}
	if op, ok := c.Operation.(control.MarshalApprove); ok {
		p, trusted := auth.LocalFromContext(ctx)
		if !trusted || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
			return control.Receipt{}, authz.ErrDenied
		}
		if op.Reviewed == (control.PlanApprovalSnapshot{}) || op.Imported && op.ResumeAmendment || (op.Imported && (!isExtremeBuild || c.ExpectedRevision != op.Reviewed.Revision || c.ExpectedRevision < 1)) {
			return control.Receipt{}, model.ErrInvalid
		}
		actor = p.ID()
	}
	if _, ok := c.Operation.(control.MarshalClose); ok {
		p, trusted := auth.LocalFromContext(ctx)
		if !trusted || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
			return control.Receipt{}, authz.ErrDenied
		}
		if c.ExpectedRevision <= 0 {
			return control.Receipt{}, model.ErrInvalid
		}
		actor = p.ID()
	}
	if err := ctx.Err(); err != nil {
		return control.Receipt{}, err
	}
	if op, ok := c.Operation.(control.MarshalPlan); ok && strings.TrimSpace(op.Goal) == "" {
		return control.Receipt{}, model.ErrInvalid
	}
	if op, ok := c.Operation.(control.MarshalAmend); ok && (strings.TrimSpace(op.Reason) == "" || c.ExpectedRevision <= 0) {
		return control.Receipt{}, model.ErrInvalid
	}
	var stallRetry control.MarshalResume
	byItself := false
	if op, ok := c.Operation.(control.MarshalResume); ok {
		byItself = op.ByItself || op.StalledTask != ""
		op.ByItself = false
		c.Operation = op
	}
	if op, ok := c.Operation.(control.MarshalResume); ok && op != (control.MarshalResume{}) {
		if op.StalledTask == "" || op.StalledAttempt < 1 {
			return control.Receipt{}, model.ErrInvalid
		}
		stallRetry = op
		// Use the same durable command receipt across clients and restarts.
		key := op.StallRetryKey(c.TargetID)
		c.RequestID, c.IdempotencyKey = key, key
		c.SessionID = ""
	}
	if c.RequestID == "" || c.IdempotencyKey == "" || c.TargetID == "" {
		return control.Receipt{}, model.ErrInvalid
	}
	if err := h.runtime.requireLifecycleOwner(); err != nil {
		return control.Receipt{}, err
	}
	switch c.Operation.(type) {
	case control.MarshalStop, control.MarshalClose, control.MarshalPlan:
		// Stopping, closing and delivering finish a run; planning asks for
		// the project's own work mode.
	default:
		if err := h.runtime.Marshal().autoRunLocked(ctx, c.TargetID); err != nil {
			return control.Receipt{}, err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return control.Receipt{}, os.ErrClosed
	}
	if old, ok := h.commands[c.RequestID]; ok {
		if old != c {
			return control.Receipt{}, model.ErrConflict
		}
		return h.receipts[c.RequestID], nil
	}
	var amendDecisionPayload *control.MarshalAmendDecide
	if op, ok := c.Operation.(control.MarshalAmendDecide); ok {
		amendDecisionPayload = &op
	}
	var approvalPayload *control.MarshalApprove
	if op, ok := c.Operation.(control.MarshalApprove); ok {
		approvalPayload = &op
	}
	var planPayload *control.MarshalPlan
	if op, ok := c.Operation.(control.MarshalPlan); ok {
		planPayload = &op
	}
	var amendPayload *control.MarshalAmend
	if op, ok := c.Operation.(control.MarshalAmend); ok {
		amendPayload = &op
	}
	var deliveryPayload *control.MarshalAuthorizeDelivery
	if op, ok := c.Operation.(control.MarshalAuthorizeDelivery); ok {
		deliveryPayload = &op
	}
	var usePlanPayload *control.MarshalUsePlan
	if op, ok := c.Operation.(control.MarshalUsePlan); ok {
		if (op.PlanID == "") != (op.PlanVersion == 0) || op.PlanVersion < 0 {
			return control.Receipt{}, model.ErrInvalid
		}
		if op != (control.MarshalUsePlan{}) {
			usePlanPayload = &op
		}
	}
	var stallPayload *control.MarshalResume
	if stallRetry.StalledTask != "" {
		stallPayload = &stallRetry
	}
	payload, _ := json.Marshal(struct {
		Target, Key, Session, Operation string
		Expected                        int64
		AmendDecision                   *control.MarshalAmendDecide       `json:",omitempty"`
		Amend                           *control.MarshalAmend             `json:",omitempty"`
		Plan                            *control.MarshalPlan              `json:",omitempty"`
		Approval                        *control.MarshalApprove           `json:",omitempty"`
		Delivery                        *control.MarshalAuthorizeDelivery `json:",omitempty"`
		ManualStop                      *control.MarshalStop              `json:",omitempty"`
		StallRetry                      *control.MarshalResume            `json:",omitempty"`
		UsePlan                         *control.MarshalUsePlan           `json:",omitempty"`
	}{c.TargetID, c.IdempotencyKey, c.SessionID, c.Operation.Name(), c.ExpectedRevision, amendDecisionPayload, amendPayload, planPayload, approvalPayload, deliveryPayload, manualStop, stallPayload, usePlanPayload})
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	saved, readErr := h.runtime.Store().HostCommandReceipt(ctx, h.runtime.ProjectID(), c.RequestID, c.IdempotencyKey)
	if readErr == nil {
		if saved.Digest != digest {
			return control.Receipt{}, model.ErrConflict
		}
		return control.Receipt{RequestID: saved.RequestID, TargetID: saved.TargetID, State: control.ReceiptState(saved.State)}, nil
	}
	if !errors.Is(readErr, model.ErrNotFound) {
		return control.Receipt{}, readErr
	}
	receipt := control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, State: control.Completed}
	record := store.HostCommandReceipt{ProjectID: h.runtime.ProjectID(), RequestID: c.RequestID, IdempotencyKey: c.IdempotencyKey, Digest: digest, TargetID: c.TargetID, State: int(control.Completed)}
	if op, stop := c.Operation.(control.MarshalStop); stop {
		attempt := op.AttemptID
		if attempt == "" {
			attempt = h.runtime.manualAttempts.requestForRun(c.TargetID)
			if e := h.executions[c.TargetID]; attempt == "" && (e == nil || !e.state.Running) && len(h.nativeCancels[c.TargetID]) == 0 {
				return control.Receipt{}, model.ErrNotFound
			}
		}
		if op.AttemptID != "" {
			record.State = int(control.Failed)
			receipt.State = control.Failed
		}
		if err := h.runtime.Store().AdmitHostCommand(ctx, record); err != nil {
			return control.Receipt{}, err
		}
		if attempt != "" {
			settleCtx := context.WithoutCancel(ctx)
			stopped, err := h.runtime.StopManualAttempt(settleCtx, c.TargetID, attempt)
			if op.AttemptID != "" {
				if err != nil {
					return control.Receipt{}, err
				}
				// A step that is no attempt, planning for example, has only its request.
				if stopped = stopped || h.manualRequests.end(attempt); stopped {
					if err := h.runtime.Store().FinishHostCommand(settleCtx, h.runtime.ProjectID(), c.RequestID, int(control.Completed)); err != nil {
						return control.Receipt{}, err
					}
					receipt.State = control.Completed
				}
			}
		}
		if op.AttemptID == "" {
			if e := h.executions[c.TargetID]; e != nil && e.state.Running {
				e.state.StopCause = "owner"
				e.cancel()
			}
			for _, cancel := range h.nativeCancels[c.TargetID] {
				cancel()
			}
			delete(h.nativeCancels, c.TargetID)
		}
	} else {
		if e := h.executions[c.TargetID]; e != nil && e.state.Running {
			if _, closeRun := c.Operation.(control.MarshalClose); closeRun && OwnerDeliveryRequired(e.state.Run) {
				return control.Receipt{}, ErrOwnerDeliveryRequired
			}
			if deliveryPayload != nil || amendPayload != nil || amendDecisionPayload != nil || usePlanPayload != nil {
				return control.Receipt{}, model.ErrConflict
			}
			return h.receipts[e.state.RequestID], nil
		}
		// One execution reservation per host. Never hold this lock in Execute.
		for _, e := range h.executions {
			if e.state.Running {
				return control.Receipt{}, model.ErrConflict
			}
		}
		service := h.services[c.TargetID]
		if service == nil {
			return control.Receipt{}, model.ErrUnavailable
		}
		if amendDecisionPayload == nil {
			if _, err := loadPendingAmendment(ctx, service, c.TargetID); err == nil {
				return control.Receipt{}, model.ErrConflict
			} else if !errors.Is(err, model.ErrNotFound) {
				return control.Receipt{}, err
			}
		}
		if c.ExpectedRevision != 0 {
			current, err := service.Store.GetMarshalRun(ctx, service.ProjectID, c.TargetID)
			if err != nil {
				return control.Receipt{}, err
			}
			if current.Revision != c.ExpectedRevision {
				return control.Receipt{}, model.ErrConflict
			}
			_, closeRun := c.Operation.(control.MarshalClose)
			if (closeRun || deliveryPayload != nil) && OwnerDeliveryRequired(current.Value) {
				return control.Receipt{}, ErrOwnerDeliveryRequired
			}
		}
		execCtx := ctx
		if byItself {
			var err error
			if execCtx, err = service.ContinueByItself(ctx, c.TargetID); err != nil {
				return control.Receipt{}, err
			}
		}
		record.State = int(control.Accepted)
		var releasePlanning func()
		if planPayload != nil {
			var err error
			releasePlanning, err = service.Store.BeginWorkModeActivity(ctx, service.ProjectID)
			if err != nil {
				return control.Receipt{}, err
			}
		}
		if err := h.runtime.Store().AdmitHostCommand(ctx, record); err != nil {
			if releasePlanning != nil {
				releasePlanning()
			}
			return control.Receipt{}, err
		}
		runCtx, cancel := context.WithCancel(context.WithoutCancel(execCtx))
		e := &hostExecution{state: control.MarshalExecutionState{RunID: c.TargetID, Provider: service.ModelProvider, Running: true, RequestID: c.RequestID}, cancel: cancel}
		_, e.resume = c.Operation.(control.MarshalResume)
		e.stallRetry = stallRetry
		e.resume = e.resume && stallRetry.StalledTask == ""
		if op, ok := c.Operation.(control.MarshalAmendDecide); ok {
			e.amendDecision = &op
			e.amendRevision = c.ExpectedRevision
		}
		if op, ok := c.Operation.(control.MarshalAmend); ok {
			e.amendReason, e.amendRevision = op.Reason, c.ExpectedRevision
		}
		if op, ok := c.Operation.(control.MarshalPlan); ok {
			e.planGoal = op.Goal
		}
		if op, ok := c.Operation.(control.MarshalApprove); ok {
			e.approval, e.approvalActor = &op, actor
		}
		if op, ok := c.Operation.(control.MarshalAuthorizeDelivery); ok {
			e.delivery, e.approvalActor = &op, actor
		}
		_, e.closeRun = c.Operation.(control.MarshalClose)
		if e.closeRun {
			e.approvalActor = actor
		}
		if op, ok := c.Operation.(control.MarshalUsePlan); ok {
			e.usePlan, e.usePlanRevision = &op, c.ExpectedRevision
		}
		h.executions[c.TargetID] = e
		h.latest = c.TargetID
		receipt.State = control.Accepted
		h.wg.Add(1)
		go h.execute(runCtx, c.TargetID, service, e, releasePlanning)
	}
	h.commands[c.RequestID] = c
	h.receipts[c.RequestID] = receipt
	return receipt, nil
}
func (h *ExecutionHost) execute(ctx context.Context, id string, s *MarshalService, e *hostExecution, releasePlanning func()) {
	defer h.wg.Done()
	keepNativeTurn := false
	defer func() {
		if !keepNativeTurn {
			e.cancel()
		}
	}()
	observe := func(run marshal.Run) {
		data, _ := json.Marshal(run)
		h.mu.Lock()
		var copied marshal.Run
		_ = json.Unmarshal(data, &copied)
		e.state.Run = copied
		e.state.Continuations = executionContinuations(run)
		h.mu.Unlock()
		h.deliverNotices(context.WithoutCancel(ctx), id)
		h.hub.Publish(id, 0)
	}
	var run marshal.Run
	var err error
	if e.amendReason != "" {
		var draft MarshalDraft
		var major bool
		draft, major, err = s.ProposeAmend(ctx, id, e.amendReason)
		if err == nil && major {
			err = h.savePendingAmendment(ctx, s, id, e.amendReason, draft, e.amendRevision)
		}
		if err == nil && !major {
			run, err = s.ApplyAmendDraftBound(ctx, id, e.amendReason, draft, 0, e.amendRevision)
		}
	}
	if e.amendDecision != nil {
		run, err = h.decidePendingAmendment(ctx, s, id, *e.amendDecision, e.amendRevision)
	}
	if e.delivery != nil {
		authorized := *s
		authorized.ApprovalActor = func(_ context.Context, runID, purpose string) (string, error) {
			if runID == id && purpose == "standing-close:"+e.delivery.Digest {
				return e.approvalActor, nil
			}
			return "", authz.ErrDenied
		}
		err = authorized.AuthorizeDelivery(ctx, id, e.delivery.Digest)
		if err == nil {
			run, err = s.Resume(ctx, id)
		}
	}
	if e.closeRun {
		authorized := *s
		authorized.ApprovalActor = func(_ context.Context, runID, purpose string) (string, error) {
			if runID == id && purpose == "close" {
				return e.approvalActor, nil
			}
			return "", authz.ErrDenied
		}
		err = authorized.Close(ctx, id)
	}
	if e.approval != nil {
		authorized := *s
		authorized.ApprovalActor = func(_ context.Context, runID, purpose string) (string, error) {
			if runID == id && purpose == "plan" {
				return e.approvalActor, nil
			}
			return "", authz.ErrDenied
		}
		if e.approval.Imported {
			run, err = s.ApproveImportedPlan(ctx, id, e.approval.Reviewed)
		} else if e.approval.ResumeAmendment {
			run, err = authorized.ApproveAndResumeAmendment(ctx, id, e.approval.Reviewed)
		} else {
			run, err = authorized.Approve(ctx, id, e.approval.Reviewed)
		}
	}
	if e.usePlan != nil {
		run, err = s.UseApprovedPlan(ctx, id, *e.usePlan, e.usePlanRevision)
	}
	if e.planGoal != "" {
		run, err = func() (marshal.Run, error) {
			defer releasePlanning()
			settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
			if err != nil {
				return marshal.Run{}, err
			}
			return s.startPlanning(ctx, id, e.planGoal, settings.Value.Budget)
		}()
	} else if e.resume {
		run, err = s.Resume(ctx, id)
	}
	shouldExecute := e.amendDecision == nil && e.amendReason == "" && !e.closeRun && e.planGoal == "" && err == nil
	if e.resume || e.approval != nil || e.delivery != nil {
		shouldExecute = shouldExecute && run.State != marshal.Closed && run.State != marshal.Drafting && run.State != marshal.AwaitingUser
	}
	if e.approval != nil && !run.HasPlanCheckRecheck() && !OwnerDeliveryRequired(run) && run.Settings.AcceptanceMode == marshal.AcceptMarshal && !run.ValidCloseAuthorization() {
		shouldExecute = false
	}
	if shouldExecute && run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		run, err = s.execute(ctx, id, MarshalTaskBrief, observe, e.stallRetry)
	}
	if saved, readErr := s.Snapshot(context.WithoutCancel(ctx), id); readErr == nil {
		run = saved
	}
	observe(run)
	keepNativeTurn = h.runtime.MarshalNativeApprovalWaiting(s, run)
	h.mu.Lock()
	if keepNativeTurn && !h.closed && ctx.Err() == nil {
		h.nativeCancels[id] = append(h.nativeCancels[id], e.cancel)
	} else {
		keepNativeTurn = false
	}
	e.state.Running = false
	receipt := h.receipts[e.state.RequestID]
	receipt.State = control.Completed
	if err != nil {
		e.state.Error = redactWorkerDiagnostic(err.Error())
		var stop *DeliveryStopError
		if errors.As(err, &stop) {
			e.state.DeliveryStop = &control.MarshalDeliveryStop{Reason: redactWorkerDiagnostic(stop.Reason), Next: redactWorkerDiagnostic(stop.Next), RetryClose: e.closeRun}
		}
		receipt.State = control.Failed
	}
	h.mu.Unlock()
	if persistErr := h.runtime.Store().FinishHostCommand(context.WithoutCancel(ctx), h.runtime.ProjectID(), e.state.RequestID, int(receipt.State)); persistErr != nil {
		// Admission remains durable even if its terminal update cannot commit.
		receipt.State = control.Accepted
	}
	h.mu.Lock()
	h.receipts[e.state.RequestID] = receipt
	h.mu.Unlock()
	h.hub.Publish(id, 0)
}

func (h *ExecutionHost) Snapshot(ctx context.Context, q control.Query) (control.Snapshot, error) {
	query, ok := q.(control.MarshalExecution)
	if !ok {
		return h.ControlAdapter.Snapshot(ctx, q)
	}
	if err := ctx.Err(); err != nil {
		return control.Snapshot{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if query.ID == "" {
		query.ID = h.latest
	}
	e := h.executions[query.ID]
	if e == nil {
		s := h.services[query.ID]
		if s == nil {
			return control.Snapshot{}, model.ErrNotFound
		}
		run, err := s.Snapshot(ctx, query.ID)
		if err != nil {
			return control.Snapshot{}, err
		}
		e = &hostExecution{state: control.MarshalExecutionState{RunID: query.ID, Provider: s.ModelProvider, Run: run}}
	}
	// Copy the complete observation, including nested task slices and maps.
	data, err := json.Marshal(e.state)
	if err != nil {
		return control.Snapshot{}, err
	}
	var state control.MarshalExecutionState
	if err = json.Unmarshal(data, &state); err != nil {
		return control.Snapshot{}, err
	}
	if s := h.services[query.ID]; s != nil {
		if pause := state.Run.Pause; !state.Running && (state.Run.PlanID != "" && takesPlanChange(state.Run) || state.Run.AmendmentPendingResume ||
			state.Run.ReworkDropTask() != "" || pause != nil && pause.Code == marshal.CodePlanCheckFix) {
			// A live planner can stage a changed plan after this execution ended.
			// Project its durable revision instead of the final pause snapshot.
			run, err := s.Snapshot(ctx, query.ID)
			if err != nil {
				return control.Snapshot{}, err
			}
			state.Run = run
		}
		pending, err := loadPendingAmendment(ctx, s, query.ID)
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return control.Snapshot{}, err
		}
		if err == nil {
			_, currentRevision, err := s.load(ctx, query.ID)
			if err != nil {
				return control.Snapshot{}, err
			}
			state.PendingAmendment = &control.PendingAmendment{CurrentRevision: currentRevision, Digest: pending.Digest, Reason: pending.Reason, Revision: pending.Revision, Plan: pending.Draft.Plan, Tasks: pending.Draft.Tasks}
		}
	}
	return control.Snapshot{MarshalExecution: state, Cursor: h.hub.Cursor()}, nil
}
func (h *ExecutionHost) Receipt(ctx context.Context, id string) (control.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return control.Receipt{}, err
	}
	h.mu.Lock()
	r, ok := h.receipts[id]
	h.mu.Unlock()
	if ok {
		return r, nil
	}
	saved, err := h.runtime.Store().HostCommandReceipt(ctx, h.runtime.ProjectID(), id, "")
	if err == nil {
		return control.Receipt{RequestID: saved.RequestID, TargetID: saved.TargetID, State: control.ReceiptState(saved.State)}, nil
	}
	if !errors.Is(err, model.ErrNotFound) {
		return control.Receipt{}, err
	}
	return h.ControlAdapter.Receipt(ctx, id)
}
func (h *ExecutionHost) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		h.manualRequests.endAll()
		if h.ownerQuestionCancel != nil {
			h.ownerQuestionCancel()
		}
		for _, cancel := range h.queuedOwnerAnswerCancels {
			cancel()
		}
		if h.proposalDecisionCancel != nil {
			h.proposalDecisionCancel()
		}
		for submission := range h.proposalSubmissions {
			submission.cancel()
		}
		if h.recoveryCancel != nil {
			h.recoveryCancel()
		}
		if h.limitRecoveryCancel != nil {
			h.limitRecoveryCancel()
		}
		for _, cancels := range h.nativeCancels {
			for _, cancel := range cancels {
				cancel()
			}
		}
		for _, e := range h.executions {
			if e.state.Running {
				e.state.StopCause = "shutdown"
				e.cancel()
			}
		}
		go func() {
			h.brokers.shutdown()
			h.wg.Wait()
			h.shutdownErr = h.nativeTransport.Close()
			h.runtime.ownerMu.Lock()
			h.runtime.executionHostActive = false
			h.runtime.ownerMu.Unlock()
			h.hub.Close()
			close(h.done)
		}()
	}
	h.mu.Unlock()
	select {
	case <-h.done:
		return h.shutdownErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SetNoticeSink installs a transport-only sink. It must not retain a workspace;
// delivery continues with no subscribers and uses stable outbox event IDs.
func (h *ExecutionHost) SetNoticeSink(sink func(string, string) error) {
	h.mu.Lock()
	h.noticeSink = sink
	h.mu.Unlock()
}
func (h *ExecutionHost) deliverNotices(ctx context.Context, id string) {
	h.mu.Lock()
	sink := h.noticeSink
	h.mu.Unlock()
	if sink == nil {
		return
	}
	_, _ = h.runtime.DeliverPendingNotices(ctx, "marshal-chat", id, func(entry store.NoticeOutboxEntry, rendered string) error {
		return sink(entry.EventID, MarshalNoticeText(entry, rendered))
	})
}

func (r *Runtime) MarshalNativeApprovalWaiting(s *MarshalService, run marshal.Run) bool {
	if r == nil {
		return false
	}
	if r.Execution() == nil || len(run.Tasks) == 0 {
		return false
	}
	runs, err := r.Execution().ListRuns(context.Background())
	if err != nil {
		return false
	}
	for _, p05 := range runs {
		if p05.PlanID != run.PlanID || p05.PlanVersion != run.PlanVersion || string(p05.ProjectID) != string(s.CanonicalPlanProjectID()) || p05.State != execution.RunNeedsApproval {
			continue
		}
		for _, task := range p05.Tasks {
			if task.State == execution.TaskNeedsApproval && task.NativeTurn != nil {
				return true
			}
		}
	}
	return false
}

// NativeTransport is the app-owned launch service selected at composition.
func (h *ExecutionHost) NativeTransport() *NativeTransport { return h.nativeTransport }
