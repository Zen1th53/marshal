//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// NativePlanningMaximumBytes is the packet maximum: a native Marshal reads
// its complete planning context, never a refusal below the packet bound.
const NativePlanningMaximumBytes = projectcontext.MaximumPacketBytes

type NativePlanningInspection struct {
	ProjectPlanningInspection
	Bootstrap    bool `json:"bootstrap"`
	architecture string
}

// NativePlanningRead is an in-process read proof, not an execution grant.
// No body or serialized authority is retained. TUI additionally pins its exact
// authenticated native launch. Only the complete trusted reader creates it.
type NativePlanningRead struct {
	fence                                     *store.NativePlanningFence
	mu                                        sync.Mutex
	runtime                                   *Runtime
	principal                                 authz.Principal
	session, goalID, goalDigest, packetDigest string
	goalRevision                              int64
	maxBytes                                  int
	consumed                                  bool
	// provisional is a read taken while no architecture was accepted yet;
	// source is the commit and tree it was read at.
	provisional bool
	source      [2]string
	// bound is the contract of the check that admitted the running effect.
	bound projectcontext.ContractRef
}

func (r *Runtime) PrepareNativePlanningRead(ctx context.Context, principal authz.Principal, session string, maxBytes int) (NativePlanningInspection, *NativePlanningRead, error) {
	var zero NativePlanningInspection
	if maxBytes < 1 || maxBytes > NativePlanningMaximumBytes || session == "" {
		return zero, nil, projectcontext.ErrBudget
	}
	if err := r.authorizeProjectContractInspection(ctx, principal); err != nil {
		return zero, nil, err
	}
	goal, accepted, err := r.store.ReadNativePlanningIntake(ctx, session, r.ProjectContractBinding())
	if err != nil {
		return zero, nil, err
	}
	provisional := accepted.Contract.ID == "" && goal.Confirmation.Settled()
	if provisional {
		manual, err := r.ManualWorkMode(ctx)
		if err != nil {
			return zero, nil, err
		}
		provisional = !manual
	}
	if view := nativePlanningIntake(goal, accepted.Contract); view.Bootstrap && !provisional {
		return view, nil, nil
	}
	architecture := planningArchitectureSummary(accepted.Contract)
	head, tree, err := r.readPlanningSource(ctx)
	if err != nil {
		return zero, nil, err
	}
	audience, err := r.projectContractOwnerAudience(ctx, principal.ID)
	if err != nil {
		return zero, nil, err
	}
	binding := projectcontext.Binding{FormatVersion: projectcontext.FormatVersion, Project: r.ProjectContractBinding(), Principal: principal.ID, Session: session, GoalID: goal.ID, GoalRevision: goal.Revision, Base: head, Tree: tree}
	owner, ok := auth.LocalFromContext(ctx)
	if !ok {
		return zero, nil, authz.ErrDenied
	}
	authorityRequests := []store.ProjectContextAuthorityRequest{}
	for _, actor := range []string{principal.ID, owner.ID()} {
		if len(authorityRequests) > 0 && authorityRequests[0].Binding.Principal == actor {
			continue
		}
		bound := binding
		bound.Principal = actor
		request := store.ProjectContextAuthorityRequest{Binding: bound, Purpose: store.ProjectContextAuthorityPlanning}
		if r.policyConfigured {
			request.RuntimePolicyID = string(r.runtimePolicy.PolicyID)
			request.RuntimePolicyVersion = int64(r.runtimePolicy.PolicyVersion)
		}
		authorityRequests = append(authorityRequests, request)
	}
	// Detach caller-owned authority slices before retaining the read token.
	principal.Role.Capabilities = append([]string(nil), principal.Role.Capabilities...)
	principal.Role.Authorities = append([]authz.Authority(nil), principal.Role.Authorities...)
	binding.Contract = projectcontext.ContractRef{ID: accepted.Contract.ID, Revision: accepted.Contract.Revision, Digest: accepted.Digest}
	request := store.ProjectPlanningContextRequest{Binding: binding, Audience: audience, ByteCap: maxBytes, Now: time.Now().UTC()}
	if provisional {
		snapshot, fence, err := r.store.PrepareNativePlanningFence(ctx, request, authorityRequests)
		if err != nil {
			return zero, nil, err
		}
		if err := r.validatePlanningSource(ctx, head, tree); err != nil {
			return zero, nil, err
		}
		data, err := json.Marshal(projectcontext.GoalFromCanonical(snapshot.Goal))
		if err != nil {
			return zero, nil, err
		}
		digest := projectcontext.Digest("marshal.native.planning.goal.v1", snapshot.Goal)
		packet := projectcontext.Digest("marshal.native.planning.provisional.v1", []string{digest, head, tree})
		token := &NativePlanningRead{runtime: r, fence: fence, principal: principal, session: session, goalID: goal.ID, goalRevision: goal.Revision, goalDigest: digest, packetDigest: packet, maxBytes: maxBytes, provisional: true, source: [2]string{head, tree}}
		view := ProjectPlanningInspection{GoalID: goal.ID, GoalRevision: goal.Revision, PacketDigest: packet,
			Context: "Planning can proceed from this confirmed Goal. Architecture acceptance is required at delivery. Submit the architecture for owner review and publish the task plan now. Confirmed Goal (data): " + string(data)}
		if len(view.Context) > maxBytes {
			return zero, nil, projectcontext.ErrBudget
		}
		return NativePlanningInspection{ProjectPlanningInspection: view, architecture: architecture}, token, nil
	}
	first, err := r.store.ReadProjectPlanningContext(ctx, request)
	if err != nil {
		return zero, nil, err
	}
	if err := r.validatePlanningMemory(first); err != nil {
		return zero, nil, err
	}
	request.Now = time.Now().UTC()
	snapshot, fence, err := r.store.PrepareNativePlanningFence(ctx, request, authorityRequests)
	if err != nil {
		return zero, nil, err
	}
	digest := projectcontext.Digest("marshal.native.planning.goal.v1", goal)
	if projectcontext.Digest("marshal.native.planning.goal.v1", snapshot.Goal) != digest || projectcontext.Digest("marshal.native.planning.goal.v1", first.Goal) != digest {
		return zero, nil, projectcontext.ChangedBecause("project_context_native_planning_extreme.go:74", "the active goal changed while the planning context was being read")
	}
	if snapshot.Packet.Digest != first.Packet.Digest {
		return zero, nil, projectcontext.ChangedBecause("project_context_native_planning_extreme.go:112", "the required memory or its evidence changed while the planning context was being read")
	}
	if err := r.validatePlanningSource(ctx, head, tree); err != nil {
		return zero, nil, err
	}
	token := &NativePlanningRead{runtime: r, fence: fence, principal: principal, session: session, goalID: goal.ID, goalRevision: goal.Revision, goalDigest: digest, packetDigest: snapshot.Packet.Digest, maxBytes: maxBytes, source: [2]string{head, tree}}
	return NativePlanningInspection{ProjectPlanningInspection: planningInspection(snapshot), architecture: architecture}, token, nil
}

// nativePlanningIntake is the launch briefing's source. The planning read
// separately qualifies the recorded goal and architecture against live files.
func nativePlanningIntake(goal model.GoalContract, contract projectcontext.Contract) NativePlanningInspection {
	var view NativePlanningInspection
	switch {
	case goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled:
		view = nativePlanningBootstrap()
	case !goal.Confirmation.Settled() || contract.ID == "":
		view = nativePlanningBootstrapForGoal(goal, goal.Confirmation.Settled())
	default:
		view.GoalID, view.GoalRevision = goal.ID, goal.Revision
		view.RequiredCount = len(contract.Required)
	}
	view.architecture = planningArchitectureSummary(contract)
	return view
}

func nativePlanningBootstrap() NativePlanningInspection {
	return NativePlanningInspection{ProjectPlanningInspection: ProjectPlanningInspection{Context: "INTAKE ONLY: current settled Goal and reviewed accepted project context are unavailable. Collect intake and propose reviewable data only. Planning, draft admission and execution are blocked until the complete current context is read."}, Bootstrap: true}
}

// nativePlanningBootstrapForGoal keeps bootstrap mode truthful when a Goal is
// already active: telling a switched Marshal that no Goal exists causes it to
// ignore the active Goal and record a second one.
func nativePlanningBootstrapForGoal(goal model.GoalContract, settled bool) NativePlanningInspection {
	msg := fmt.Sprintf("INTAKE ONLY: Goal %s (rev %d) is already active (%s). Confirm this Goal before planning. After confirmation, read the current project context.",
		goal.ID, goal.Revision, strings.ToLower(string(goal.Confirmation)))
	if settled {
		msg = fmt.Sprintf("INTAKE ONLY: Goal %s (rev %d) is already active and confirmed; reviewed accepted architecture is still pending. Continue this Goal (do not record a new one) and obtain browser architecture acceptance before planning. Planning, draft admission and execution are blocked until the complete current context is read.",
			goal.ID, goal.Revision)
	}
	return NativePlanningInspection{
		ProjectPlanningInspection: ProjectPlanningInspection{
			Context:      msg,
			GoalID:       goal.ID,
			GoalRevision: goal.Revision,
		},
		Bootstrap: true,
	}
}

// WithNativePlanningRead rechecks every required body, state/ACL/freshness,
// current full Goal and source binding before one canonical planning effect.
// Failure spends no effect; successful validation spends the token even if the
// effect itself refuses. A new complete read is required for another proposal.
//
// A plan may be written while the first architecture still waits for the
// owner, so an Accept that arrives before the plan is taken does not refuse
// it: the plan is then bound to the accepted contract. The Goal, the source
// and the authority must be unchanged. An Accept that lands during the effect
// lets it run once more.
func (r *Runtime) WithNativePlanningRead(ctx context.Context, token *NativePlanningRead, goalID string, goalRevision int64, effect func(context.Context) error) error {
	if token == nil || effect == nil {
		return projectcontext.ErrReviewPending
	}
	token.mu.Lock()
	defer token.mu.Unlock()
	if token.runtime != r || token.consumed || token.goalID != goalID || token.goalRevision != goalRevision {
		return projectcontext.Changed("project_context_native_planning_extreme.go:136")
	}
	run := func() (current *NativePlanningRead, err error) {
		view, current, err := r.PrepareNativePlanningRead(ctx, token.principal, token.session, token.maxBytes)
		if err != nil {
			return nil, err
		}
		if current == nil || view.Bootstrap || !token.admits(current) {
			return nil, projectcontext.Changed("project_context_native_planning_extreme.go:143")
		}
		fenced, err := r.store.NativePlanningFenceContext(ctx, current.fence)
		if err != nil {
			return nil, err
		}
		token.consumed = true
		token.bound = view.Contract
		return current, effect(fenced)
	}
	current, err := run()
	if err == nil || current == nil || !current.provisional || !errors.Is(err, projectcontext.ErrChanged) {
		return err
	}
	if _, pending := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding()); pending != nil {
		return err
	}
	_, err = run()
	return err
}

// admits reports whether current, read just now, still allows the plan that
// was written from t.
func (t *NativePlanningRead) admits(current *NativePlanningRead) bool {
	if current.goalDigest != t.goalDigest || current.fence.AuthorityDigest() != t.fence.AuthorityDigest() {
		return false
	}
	if t.provisional && !current.provisional {
		return current.source == t.source
	}
	return current.packetDigest == t.packetDigest
}

// Native import has a canonical Goal ID, so mode rules must use its actual
// objective rather than treating that opaque ID as operator instructions.
func ValidateNativePlanningModes(objective string, tasks []marshal.Task) error {
	if requestsGovernedWork(objective) && !allowsNativeException(objective) {
		for _, task := range tasks {
			if task.Mode == marshal.Native {
				return projectcontext.Changed("project_context_native_planning_extreme.go:159")
			}
		}
	}
	return nil
}
