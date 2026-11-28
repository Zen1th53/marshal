//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// nativePlanningCombinedMaximumBytes is a plain guard on a launch's whole
// hidden prompt (protocol, intake, launch scan, cross-agent memory and the
// short architecture pointer). Codex takes it as one argv element and Linux
// refuses any single argument over 128 KiB (MAX_ARG_STRLEN). The project
// architecture and planning context are never inlined: the Marshal reads them
// from the store through marshal_project_contract_context.
const nativePlanningCombinedMaximumBytes = 96 << 10

type nativePlanningLeaseRead = app.NativePlanningLeaseRead

const nativePlanningPageBytes = 12 << 10

func (w *Workspace) nativePlanningOwnerContext(ctx context.Context) (context.Context, error) {
	control := w.controlSource()
	if control == nil {
		return nil, errNoRuntime
	}
	authority, _ := control.Authority.(*runtimeControlAuthority)
	if authority == nil || authority.runtime != w.runtime || authority.localControl == nil {
		return nil, errNoRuntime
	}
	return authority.localControl.Context(ctx), nil
}

// Called only while preparing a newly generated owned launch. Complete memory
// is delivered through the same hidden channel as the protocol, as data only.
// A draft proof is minted solely by an explicit current MCP context read.
func (w *Workspace) prepareNativePlanningLaunch(ctx context.Context, l *proposalMCPLease, root string, args []string, dir *briefingDir) ([]string, error) {
	ownerCtx, err := w.nativePlanningOwnerContext(ctx)
	if err != nil {
		return nil, err
	}
	principal := authz.Principal{ID: l.owner, Role: authz.Role{Name: "marshal", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
	view, _, err := w.runtime.PrepareNativePlanningRead(ownerCtx, principal, w.sessionID, app.NativePlanningMaximumBytes)
	if err != nil {
		return nil, err
	}
	out, err := appendNativePlanningHiddenExact(l.provider, root, args, dir, w.nativePlanningPointer(ownerCtx, view, true))
	if err != nil {
		w.recordAdapterLimitError(ctx, "", "native_planning_launch", err)
	}
	return out, err
}

// nativePlanningPointer is all a launch carries about the project
// architecture and planning context: what is current and where to read it.
// The contract body, Goal and mandatory memories stay in the store and are
// read through marshal_project_contract_context, which also mints the one
// read that admits a draft.
func (w *Workspace) nativePlanningPointer(ctx context.Context, view app.NativePlanningInspection, tools bool) string {
	var b strings.Builder
	b.WriteString("PROJECT ARCHITECTURE AND PLANNING CONTEXT — NOT INCLUDED HERE (DATA ONLY; no execution grant).\n")
	if w.store == nil || w.runtime == nil {
		b.WriteString("- Architecture state unavailable at launch.\n")
	} else if accepted, err := w.store.ReadAcceptedProjectContract(ctx, w.runtime.ProjectContractBinding()); err == nil {
		active := 0
		for _, c := range accepted.Contract.Components {
			if !c.Removed {
				active++
			}
		}
		fmt.Fprintf(&b, "- Accepted project contract %s revision %d: %d components (%d active), %d connections.\n", accepted.Contract.ID, accepted.Contract.Revision, len(accepted.Contract.Components), active, len(accepted.Contract.Connections))
	} else {
		b.WriteString("- No accepted project architecture yet.\n")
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

func (w *Workspace) nativePlanningContinue(l *proposalMCPLease, readID string, page int) (json.RawMessage, error) {
	return w.memoryBroker().ContinuePlanning(&l.planning, readID, page)
}

func (w *Workspace) readNativePlanningMCP(ctx context.Context, l *proposalMCPLease) (json.RawMessage, error) {
	return w.memoryBroker().ReadPlanning(ctx, brokerLaunch(l), w.sessionID, &l.planning)
}

func (w *Workspace) withNativePlanningDraftRead(ctx context.Context, provider, goalID string, revision int64, effect func(context.Context) error) error {
	w.proposalMCP.mu.Lock()
	defer w.proposalMCP.mu.Unlock()
	l := w.proposalMCP.active
	if err := w.validateProposalLease(l); err != nil {
		return err
	}
	if canonicalNeutralProvider(provider) != l.provider {
		return projectcontext.Changed("planning provider binding")
	}
	return w.memoryBroker().WithPlanningDraftRead(ctx, brokerLaunch(l), &l.planning, goalID, revision, effect)
}

// The task list has no canonical Goal authority. Only its deterministic
// materializer placeholder may be replaced with the currently read host Goal;
// any conflicting explicit canonical binding/pin is refused.
// errNoNativePlanningRead is the refusal of a draft published without a
// current marshal_project_contract_context read on the live launch. It keeps
// the REQUIRED_CONTEXT_REVIEW_PENDING class and names the missing evidence,
// so the Marshal reads the context instead of re-verifying workers.
var errNoNativePlanningRead = app.ErrNoNativePlanningRead

func (w *Workspace) persistNativePlanningDraft(ctx context.Context, provider string, service *app.MarshalService, runID string, draft app.MarshalDraft, budget marshal.Budget) (marshal.Run, error) {
	w.proposalMCP.mu.Lock()
	l := w.proposalMCP.active
	if err := w.validateProposalLease(l); err != nil {
		w.proposalMCP.mu.Unlock()
		return marshal.Run{}, err
	}
	if canonicalNeutralProvider(provider) != l.provider {
		w.proposalMCP.mu.Unlock()
		return marshal.Run{}, projectcontext.Changed("planning provider binding")
	}
	run, warnings, err := w.memoryBroker().PersistPlanningDraft(ctx, brokerLaunch(l), w.sessionID, &l.planning, service, runID, draft, budget)
	w.proposalMCP.mu.Unlock()
	if adviceErr := writeMarshalPlanningAdvice(service.Repository, runID, warnings); adviceErr != nil {
		w.logTUIError("planning advice not delivered", adviceErr)
	}
	return run, err
}

// nativePlanningLaunchLimit refuses a launch whose hidden instructions do
// not fit, naming the part and both sizes. The planning context itself is
// never inlined (it is paged through the context read), so the way on is
// to shorten the named part, not to retry.
func nativePlanningLaunchLimit(provider, part string, size int) error {
	subject := fmt.Sprintf("%s hidden %s", provider, part)
	action := "Shorten the " + part + ": keep the mandatory protocol whole and move optional material into the paged marshal_project_contract_context read."
	return model.NewLimitError(fmt.Errorf("%w: %s is %d bytes (cap %d). %s", projectcontext.ErrBudget, subject, size, nativePlanningCombinedMaximumBytes, action),
		model.Limit{Kind: "native_planning_launch", Subject: subject, ActualBytes: int64(size), CapBytes: nativePlanningCombinedMaximumBytes, Action: action})
}

// appendNativePlanningHiddenExact adds text as it is, or refuses with
// ErrBudget and changes nothing (neither args nor dir).
func appendNativePlanningHiddenExact(provider, root string, args []string, dir *briefingDir, text string) ([]string, error) {
	var err error
	hidden := ""
	if hiddenChannel(provider) == injectMarshalDir {
		if dir == nil {
			return nil, projectcontext.ErrBudget
		}
		if size := dir.size + len(text) + 2; size > nativePlanningCombinedMaximumBytes {
			return nil, nativePlanningLaunchLimit(provider, "briefing file", size)
		}
		data, e := os.ReadFile(dir.file())
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		// What dir.add will leave in the file, so the envelope is checked
		// before anything is written.
		hidden = string(data)
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			if dir.size > 0 {
				hidden += "\n"
			}
			hidden += trimmed + "\n"
		}
	} else {
		args, _, err = applyBriefing(provider, root, args, text, hiddenChannel(provider))
		if err != nil {
			return nil, err
		}
		// Count the actual combined hidden prompt, including protocol/intake. Raw
		// provider-specific argv/config framing is bounded separately by its writer.
		total := 0
		for i, arg := range args {
			if arg == "--append-system-prompt" && i+1 < len(args) {
				total += len(args[i+1])
			}
			if strings.HasPrefix(arg, "--append-system-prompt=") {
				total += len(strings.TrimPrefix(arg, "--append-system-prompt="))
			}
			if strings.HasPrefix(arg, "developer_instructions=") {
				total += len(strings.TrimPrefix(arg, "developer_instructions="))
			}
		}
		if total > nativePlanningCombinedMaximumBytes {
			return nil, nativePlanningLaunchLimit(provider, "system prompt", total)
		}
	}
	envelope, e := json.Marshal(struct {
		Provider string
		Args     []string
		Hidden   string
	}{provider, args, hidden})
	if e != nil {
		return nil, e
	}
	if len(envelope) > nativePlanningCombinedMaximumBytes {
		return nil, nativePlanningLaunchLimit(provider, "launch arguments", len(envelope))
	}
	if hiddenChannel(provider) == injectMarshalDir {
		if _, err = dir.add(text); err != nil {
			return nil, err
		}
	}
	return args, nil
}

// Standalone/native AGY has no authenticated proposal lease. It still receives
// all available mandatory DATA, but can never import a canonical native draft.
func (w *Workspace) prepareUnleasedNativePlanningLaunch(ctx context.Context, provider, root string, args []string, dir *briefingDir) ([]string, error) {
	text := "INTAKE ONLY: no authenticated native planning lease. Draft admission and execution are blocked."
	if w.runtime != nil {
		ownerCtx, err := w.nativePlanningOwnerContext(ctx)
		if err != nil {
			return nil, err
		}
		owner, ok := auth.LocalFromContext(ownerCtx)
		if !ok {
			return nil, projectcontext.Changed("native_planning_context_extreme.go:274")
		}
		principal := authz.Principal{ID: owner.ID(), Role: authz.Role{Name: "marshal", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
		view, _, err := w.runtime.PrepareNativePlanningRead(ownerCtx, principal, w.sessionID, app.NativePlanningMaximumBytes)
		if err != nil {
			return nil, err
		}
		text += "\n" + w.nativePlanningPointer(ownerCtx, view, false)
	}
	out, err := appendNativePlanningHiddenExact(provider, root, args, dir, text)
	if err != nil {
		w.recordAdapterLimitError(ctx, "", "native_planning_launch", err)
	}
	return out, err
}
