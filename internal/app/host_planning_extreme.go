//go:build !governed

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// NativePlanningLeaseRead retains an opaque planning proof for one authenticated
// launch. The broker serializes access through its launch lifecycle lock.
type NativePlanningLeaseRead struct {
	readID                                         string
	runtime                                        *Runtime
	token                                          *NativePlanningRead
	launch, owner, provider, nativeSession, goalID string
	goalRevision                                   int64
	contract                                       projectcontext.ContractRef
	// pages holds a context too large for one MCP reply; next is the page
	// the Marshal reads next. The read admits a draft only once every page
	// has been delivered (next == len(pages)).
	pages         []string
	next          int
	packetDigest  string
	requiredCount int
	qualified     bool
}

// Complete reports whether the Marshal has received the whole context.
func (p *NativePlanningLeaseRead) Complete() bool { return p != nil && p.next >= len(p.pages) }

// nativePlanningPageBytes bounds one page's reply so it fits the proposal
// transport's 16 KiB frame with room for its envelope.
const nativePlanningPageBytes = 12 << 10

// nativePlanningPage is one page of a context too large for a single reply.
type nativePlanningPage struct {
	ProjectPlanningInspection
	ReadID string `json:"read_id"`
	Page   int    `json:"page"`
	Pages  int    `json:"pages"`
	Next   string `json:"next,omitempty"`
}

func nativePlanningPageJSON(view ProjectPlanningInspection, readID string, page int, pages []string) (json.RawMessage, error) {
	view.Context = pages[page]
	reply := nativePlanningPage{ProjectPlanningInspection: view, ReadID: readID, Page: page + 1, Pages: len(pages)}
	if page+1 < len(pages) {
		reply.Next = fmt.Sprintf("This is page %d of %d. Call marshal_project_contract_context with {\"read_id\":\"%s\",\"page\":%d} for the next page; a draft is admitted only after the last page.", page+1, len(pages), readID, page+2)
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	if len(raw) > nativePlanningPageBytes || !projectcontext.NativePlanningRPCResponseFits(raw) {
		return nil, projectcontext.ErrBudget
	}
	return raw, nil
}

// splitNativePlanningContext cuts text into pages whose replies all fit,
// on UTF-8 boundaries, shrinking the page size for heavily escaped text.
func splitNativePlanningContext(view ProjectPlanningInspection, readID string) ([]string, error) {
	for size := nativePlanningPageBytes - 2048; size >= 512; size /= 2 {
		var pages []string
		for rest := view.Context; rest != ""; {
			cut := min(size, len(rest))
			for cut < len(rest) && cut > 0 && !utf8.RuneStart(rest[cut]) {
				cut--
			}
			pages = append(pages, rest[:cut])
			rest = rest[cut:]
		}
		fits := true
		for i := range pages {
			if _, err := nativePlanningPageJSON(view, readID, i, pages); err != nil {
				fits = false
				break
			}
		}
		if fits {
			return pages, nil
		}
	}
	return nil, projectcontext.ErrBudget
}

// ContinuePlanning serves the next page of the read in progress.
func (s *MCPService) ContinuePlanning(read **NativePlanningLeaseRead, readID string, page int) (json.RawMessage, error) {
	p := *read
	if p == nil || p.readID != readID || page != p.next+1 || p.Complete() {
		*read = nil
		return nil, fmt.Errorf("%w: page %d is not the next page of a current context read; call marshal_project_contract_context again without arguments", model.ErrInvalid, page)
	}
	view := ProjectPlanningInspection{Contract: p.contract, GoalID: p.goalID, GoalRevision: p.goalRevision, PacketDigest: p.packetDigest, RequiredCount: p.requiredCount, Qualified: p.qualified}
	raw, err := nativePlanningPageJSON(view, readID, p.next, p.pages)
	if err != nil {
		*read = nil
		return nil, err
	}
	p.next++
	return raw, nil
}

// ReadPlanning returns the complete current context. One that does
// not fit a single reply is delivered in pages; it is never truncated, and
// the read admits a draft only after its last page.
// The caller serializes the authenticated launch against reads and revocation.
func (s *MCPService) ReadPlanning(ctx context.Context, l MCPLaunch, sessionID string, read **NativePlanningLeaseRead) (json.RawMessage, error) {
	*read = nil
	if s.LocalControl == nil || s.LocalControl.runtime != s.runtime {
		return nil, model.ErrUnavailable
	}
	ownerCtx := s.LocalControl.Context(ctx)
	if manual, err := s.runtime.ManualWorkMode(ownerCtx); err != nil {
		return nil, err
	} else if manual {
		return s.manualPlanningContext(ownerCtx)
	}
	principal := authz.Principal{ID: l.Owner, Role: authz.Role{Name: "marshal", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
	view, token, err := s.runtime.PrepareNativePlanningRead(ownerCtx, principal, sessionID, NativePlanningMaximumBytes)
	if err != nil {
		return nil, err
	}
	// Unsettled intake may inspect DATA, but obtains no planning proof.
	if view.Bootstrap {
		inspection, err := s.runtime.InspectProjectPlanningContext(ownerCtx, principal, sessionID, 3072)
		if errors.Is(err, model.ErrGoalNotFound) {
			// No Goal yet is the normal start of intake, not a failure: say
			// what is missing and how the Marshal establishes it.
			return BoundedProjectContractJSON(struct {
				ProjectPlanningInspection
				Missing string `json:"missing"`
				Next    string `json:"next"`
			}{view.ProjectPlanningInspection, "goal", marshalGoalNextStep})
		}
		if errors.Is(err, projectcontext.ErrReviewPending) && s.architectureAwaitsAccept(ownerCtx, sessionID) {
			// A confirmed Goal whose architecture the owner has not
			// accepted in the browser yet is the normal middle of intake,
			// not a failure: say what is missing and what to do. It is
			// data only and mints no planning proof.
			next := marshalArchitectureNextStep
			if owner, found, err := s.store.ReadOwnerAcceptedProjectContract(ownerCtx, s.runtime.ProjectContractBinding()); err == nil && found {
				next = fmt.Sprintf(marshalArchitectureOwnerAcceptedStep, owner.Submission.Contract.ID, owner.Submission.Contract.Revision, owner.Digest)
			}
			return BoundedProjectContractJSON(struct {
				ProjectPlanningInspection
				Missing string `json:"missing"`
				Next    string `json:"next"`
			}{view.ProjectPlanningInspection, "architecture", next})
		}
		if err != nil {
			return nil, err
		}
		return BoundedProjectContractJSON(inspection)
	}
	readID, err := randomPlanningReadID()
	if err != nil {
		return nil, err
	}
	raw, err := boundedNativePlanningJSON(struct {
		ProjectPlanningInspection
		ReadID string `json:"read_id"`
	}{view.ProjectPlanningInspection, readID})
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	current := &NativePlanningLeaseRead{runtime: s.runtime, token: token, launch: l.ID, owner: l.Owner, provider: l.Provider, nativeSession: l.Session, readID: readID, goalID: view.GoalID, goalRevision: view.GoalRevision, contract: view.Contract, packetDigest: view.PacketDigest, requiredCount: view.RequiredCount, qualified: view.Qualified}
	if len(raw) <= nativePlanningPageBytes && projectcontext.NativePlanningRPCResponseFits(raw) {
		*read = current
		return raw, nil
	}
	pages, err := splitNativePlanningContext(view.ProjectPlanningInspection, readID)
	if err != nil {
		return nil, err
	}
	current.pages = pages
	raw, err = nativePlanningPageJSON(view.ProjectPlanningInspection, readID, 0, pages)
	if err != nil {
		return nil, err
	}
	current.next = 1
	*read = current
	return raw, nil
}

func boundedNativePlanningJSON(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(raw) > NativePlanningMaximumBytes {
		return nil, projectcontext.ErrBudget
	}
	return raw, nil
}

// marshalArchitectureNextStep tells the Marshal what to do while the
// architecture waits for the owner's browser Accept.
const marshalArchitectureNextStep = `The architecture is not accepted yet, so there is no project context to read. Carry on with the intake: submit the architecture with marshal_project_contract_submit if it is not submitted yet (every component needs a non-empty responsibility and paths no other component lists; never write dependencies or import connections, MARSHAL extracts them from the code; every connection you state in contract.connections needs a carries that says what flows over it; and every goal success criterion and confirmed requirement must be covered in at least one component's covers list; copy the full text of goal criteria, confirmed goal scope/constraints/do-not-do, and filled confirmed requirements card lines without their captions). It opens in the browser when the person presses y on the Board, and they accept it there. Call marshal_project_contract_context again after the runtime tells you the architecture was accepted.`

// marshalArchitectureOwnerAcceptedStep is the next step when the owner
// already accepted this exact contract in the browser and only its
// application is missing.
const marshalArchitectureOwnerAcceptedStep = `The owner already accepted the architecture in the browser (contract %s, revision %d, digest %s), but it is not applied yet. Do not submit it again and do not ask the owner to accept it again: answer the pending project-contract Decision for exactly this contract with allow. If no Decision is pending, it is applied when Marshal starts again. Call marshal_project_contract_context again after that.`

// architectureAwaitsAccept reports whether the only reason the planning
// context is unavailable is the architecture: the active Goal is confirmed
// and no project contract is accepted yet. A pending required memory or an
// unconfirmed Goal still reads as the refusal it is.
func (s *MCPService) architectureAwaitsAccept(ctx context.Context, sessionID string) bool {
	if s.store == nil || s.runtime == nil {
		return false
	}
	goal, err := s.store.GetActiveGoalContract(ctx, sessionID)
	if err != nil || !goal.Confirmation.Settled() {
		return false
	}
	_, err = s.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	return errors.Is(err, projectcontext.ErrReviewPending)
}

const marshalGoalNextStep = `No Goal exists yet. Formalize the owner's request: call marshal_proposal_submit with proposal {"action":"goal","value":"<desired outcome, one line>","criteria":"<JSON array of success criteria strings>"}; the runtime creates the Goal and records your confirmation. Then call marshal_project_contract_context again.`

func randomPlanningReadID() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ID identifies the read for protocol continuation, without exposing its proof.
func (p *NativePlanningLeaseRead) ID() string {
	if p == nil {
		return ""
	}
	return p.readID
}

// WithPlanningDraftRead consumes a complete read of the exact authenticated
// launch before invoking the canonical draft path. A failed effect also consumes it.
// The caller serializes reads, replacement, revocation and application.
func (s *MCPService) WithPlanningDraftRead(ctx context.Context, l MCPLaunch, read **NativePlanningLeaseRead, goalID string, revision int64, effect func(context.Context) error) error {
	p := *read
	if !p.Complete() || p.runtime != s.runtime || p.launch != l.ID || p.owner != l.Owner || p.provider != l.Provider || p.nativeSession != l.Session {
		return projectcontext.Changed("planning launch binding")
	}
	if s.LocalControl == nil || s.LocalControl.runtime != s.runtime {
		return model.ErrUnavailable
	}
	*read = nil
	return s.runtime.WithNativePlanningRead(s.LocalControl.Context(ctx), p.token, goalID, revision, effect)
}

// ConfigurePlanning installs launch-bound app adapters. The authenticated broker
// serializes callbacks against revocation and retains the read across clients.
func (s *MCPService) ConfigurePlanning(launch MCPLaunch, sessionID string, read **NativePlanningLeaseRead) {
	planner := &MCPService{runtime: s.runtime, store: s.store, LocalControl: s.LocalControl}
	s.PlanningContinue = func(id string, page int) (json.RawMessage, error) { return planner.ContinuePlanning(read, id, page) }
	s.PlanningRead = func(ctx context.Context) (json.RawMessage, error) {
		return planner.ReadPlanning(ctx, launch, sessionID, read)
	}
	s.PlanningAbort = func(id string) {
		if (*read).ID() == id {
			*read = nil
		}
	}
}

// ConfigurePlanningRequirements retains the confirmed intake snapshot while
// reading the current Goal from the runtime on every contract submission.
func (s *MCPService) ConfigurePlanningRequirements(sessionID string, confirmed []string) {
	runtime := s.runtime
	snapshot := append([]string(nil), confirmed...)
	s.ContractRequirements = func(ctx context.Context) ([]string, error) {
		return runtime.ActiveContractRequirements(ctx, sessionID, snapshot)
	}
}

// ConfigurePlanningService binds planning adapters to host state. The launch
// broker serializes access to the read and recovery journal against revocation.
// Gate changes wake subscribed clients without retaining a terminal callback.
func (h *ExecutionHost) ConfigurePlanningService(s *MCPService, launch MCPLaunch, sessionID string, confirmed []string, read **NativePlanningLeaseRead, refusals map[string]bool) {
	s.ConfigurePlanningRequirements(sessionID, confirmed)
	s.ConfigurePlanning(launch, sessionID, read)
	s.ClearRecoveryRefusal = func(id string) { delete(refusals, id) }
	s.RefreshGates = func() { h.hub.Publish("gates", 0) }
}

// ErrNoNativePlanningRead refuses drafting before delivery of the full current context.
var ErrNoNativePlanningRead = fmt.Errorf("%w: this draft has no current project context read; call marshal_project_contract_context (its reply carries a read_id), then publish the draft again; one read admits one draft", projectcontext.ErrReviewPending)

// PersistPlanningDraft binds a model draft to the current Goal, reviewed context
// and settings while consuming the launch's one-shot read fence.
func (s *MCPService) PersistPlanningDraft(ctx context.Context, launch MCPLaunch, sessionID string, read **NativePlanningLeaseRead, service *MarshalService, runID string, draft MarshalDraft, budget marshal.Budget) (marshal.Run, []string, error) {
	p := *read
	if !p.Complete() {
		return marshal.Run{}, nil, ErrNoNativePlanningRead
	}
	goalID, revision, contract := p.goalID, p.goalRevision, p.contract
	var run marshal.Run
	var warnings []string
	err := s.WithPlanningDraftRead(ctx, launch, read, goalID, revision, func(fenced context.Context) error {
		goal, err := s.store.GetActiveGoalContract(fenced, sessionID)
		if err != nil {
			return err
		}
		if goal.ID != goalID || goal.Revision != revision {
			return projectcontext.Changed("planning goal revision")
		}
		placeholder := plan.GoalBinding{GoalID: "GOAL-" + draft.Plan.ID, Revision: 1}
		if draft.Plan.Goal != placeholder && !draft.Plan.Goal.Matches(goal) {
			return projectcontext.Changed("planning draft goal")
		}
		if draft.Plan.RequiredProjectContract != nil && *draft.Plan.RequiredProjectContract != contract {
			return projectcontext.Changed("planning draft contract")
		}
		warnings = plan.DecompositionWarnings(goal, draft.Plan.Tasks)
		warnings = append(warnings, DraftFileScopeWarnings(draft.Tasks)...)
		objective := goal.DesiredOutcome
		if err := ValidateNativePlanningModes(objective, draft.Tasks); err != nil {
			return err
		}
		settings, err := service.Store.GetMarshalSettings(fenced, service.ProjectID)
		if err != nil {
			return err
		}
		mode := EffectiveDraftPlanMode(service.EffectiveGate(), settings.Value)
		// The model's task list carries no Process 04 authority. Rebuild the
		// complete plan from the current Goal and probed harness evidence while
		// the one-shot context-read fence still holds.
		draft, err = s.runtime.PrepareNativeMarshalDraft(fenced, sessionID, draft, mode)
		if err != nil {
			return err
		}
		var preparedContract projectcontext.ContractRef
		if draft.Plan.RequiredProjectContract != nil {
			preparedContract = *draft.Plan.RequiredProjectContract
		}
		if preparedContract != contract || !draft.Plan.Goal.Matches(goal) {
			return projectcontext.Changed("planning prepared draft")
		}
		draft.Plan.ArchitectureAtDelivery = settings.Value.EffectiveWorkMode() == marshal.WorkModeAuto
		budget = settings.Value.Budget
		run, err = service.StartPlanningFromDraft(fenced, runID, goal.OriginalRequest, draft, budget)
		return err
	})
	return run, warnings, err
}

// PlanningLaunchContext inspects current planning state for an owned launch.
// Inspection alone never supplies the explicit context read required by a draft.
func (s *MCPService) PlanningLaunchContext(ctx context.Context, owner, session string, tools bool) (string, error) {
	if s.LocalControl == nil || s.LocalControl.runtime != s.runtime {
		return "", model.ErrUnavailable
	}
	ctx = s.LocalControl.Context(ctx)
	if owner == "" {
		local, ok := auth.LocalFromContext(ctx)
		if !ok {
			return "", model.ErrUnavailable
		}
		owner = local.ID()
	}
	principal := authz.Principal{ID: owner, Role: authz.Role{Name: "marshal", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
	return readPlanningLaunch(ctx, tools, func() (NativePlanningInspection, error) {
		if err := s.runtime.authorizeProjectContractInspection(ctx, principal); err != nil {
			return NativePlanningInspection{}, err
		}
		goal, accepted, err := s.store.ReadNativePlanningIntake(ctx, session, s.runtime.ProjectContractBinding())
		view := nativePlanningIntake(goal, accepted.Contract)
		if err == nil && goal.Confirmation.Settled() && accepted.Contract.ID == "" {
			manual, modeErr := s.runtime.ManualWorkMode(ctx)
			if modeErr != nil {
				return NativePlanningInspection{}, modeErr
			}
			if !manual {
				view.Context = "Architecture acceptance is pending. Continue planning from the confirmed Goal; delivery requires acceptance."
			}
		}
		return view, err
	})
}

func readPlanningLaunch(ctx context.Context, tools bool, read func() (NativePlanningInspection, error)) (string, error) {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		view, err := read()
		if err == nil {
			return planningPointer(view, tools), nil
		}
		if !errors.Is(err, projectcontext.ErrChanged) || attempt == attempts {
			return "", err
		}
		timer := time.NewTimer(time.Duration(attempt) * 25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

func planningArchitectureSummary(c projectcontext.Contract) string {
	if c.ID == "" {
		return "No accepted project architecture yet."
	}
	active := 0
	for _, component := range c.Components {
		if !component.Removed {
			active++
		}
	}
	return fmt.Sprintf("Accepted project contract %s revision %d: %d components (%d active), %d connections.", c.ID, c.Revision, len(c.Components), active, len(c.Connections))
}

// planningPointer is all a launch carries about the project
// architecture and planning context: what is current and where to read it.
// The contract body, Goal and mandatory memories stay in the store and are
// read through marshal_project_contract_context, which also mints the one
// read that admits a draft.
func planningPointer(view NativePlanningInspection, tools bool) string {
	var b strings.Builder
	b.WriteString("PROJECT ARCHITECTURE AND PLANNING CONTEXT — NOT INCLUDED HERE (DATA ONLY; no execution grant).\n")
	if view.architecture != "" {
		fmt.Fprintf(&b, "- %s\n", view.architecture)
	}
	if view.GoalID != "" {
		fmt.Fprintf(&b, "- Active Goal %s revision %d.\n", view.GoalID, view.GoalRevision)
	}
	if view.Bootstrap {
		b.WriteString("- " + view.Context + "\n")
	} else if view.RequiredCount > 0 {
		fmt.Fprintf(&b, "- %d mandatory memories apply.\n", view.RequiredCount)
	}
	if tools {
		b.WriteString("Read the complete current context with marshal_project_contract_context before drafting or planning, and again before each new draft; marshal_project_contract_read, marshal_architecture_history and marshal_architecture_at give the contract pages, its revisions and changes. Never plan from memory of an earlier revision.\n")
	} else {
		b.WriteString("This launch has no MARSHAL proposal tools, so the context cannot be read here: do not draft or plan, and do not invent or recall the architecture.\n")
	}
	return b.String()
}
