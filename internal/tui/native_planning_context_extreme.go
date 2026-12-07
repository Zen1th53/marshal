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
	if authority == nil || authority.runtime != w.runtime {
		return nil, errNoRuntime
	}
	if authority.localControlErr != nil {
		return nil, authority.localControlErr
	}
	if authority.localControl == nil {
		return nil, errNoRuntime
	}
	return authority.localControl.Context(ctx), nil
}

// Called only while preparing a newly generated owned launch. Complete memory
// is delivered through the same hidden channel as the protocol, as data only.
// A draft proof is minted solely by an explicit current MCP context read.
func (w *Workspace) prepareNativePlanningLaunch(ctx context.Context, l *proposalMCPLease, root string, args []string, dir *briefingDir) ([]string, error) {
	text, err := w.memoryBroker().PlanningLaunchContext(ctx, l.owner, w.sessionID, true)
	if err != nil {
		return nil, err
	}
	out, err := appendNativePlanningHiddenExact(l.provider, root, args, dir, text)
	if err != nil {
		w.recordAdapterLimitError(ctx, "", "native_planning_launch", err)
	}
	return out, err
}

// The Auto workflow may have recorded the architecture acceptance while the
// chat was unavailable. Wake the restarted chat only for a settled goal and
// accepted architecture. The notice carries no approval or planning proof.
func (w *Workspace) resumePlanningAfterChatRetry(ctx context.Context) {
	if w.runtime == nil || !w.chatAuthorityBound() {
		return
	}
	goal, accepted, err := w.store.ReadNativePlanningIntake(ctx, w.sessionID, w.runtime.ProjectContractBinding())
	if err == nil && goal.Confirmation.Settled() && accepted.Contract.ID != "" {
		w.tellMarshal(marshalNotePrefix + "Resume planning the active goal. Read marshal_project_contract_context and your inbox before drafting.")
	}
}

func (w *Workspace) nativePlanningContinue(l *proposalMCPLease, readID string, page int) (json.RawMessage, error) {
	return w.memoryBroker().ContinuePlanning(&l.planning, readID, page)
}

func (w *Workspace) readNativePlanningMCP(ctx context.Context, l *proposalMCPLease) (json.RawMessage, error) {
	return w.memoryBroker().ReadPlanning(ctx, brokerLaunch(l), w.sessionID, &l.planning)
}

// The caller holds the lease lock. The read is provisional until the same
// launch is validated again, so file IO cannot hold up Board or chat input.
func (w *Workspace) readPlanningWithoutLeaseLock(ctx context.Context, l *proposalMCPLease, read func(context.Context, app.MCPLaunch, string, **nativePlanningLeaseRead) (json.RawMessage, error)) (json.RawMessage, error) {
	if l.planningCancel != nil {
		return nil, errors.New("The Marshal is already reading the project files. Wait for that read to finish.")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l.planningCancel = cancel
	l.planning = nil
	launch := brokerLaunch(l)
	var result *nativePlanningLeaseRead
	w.proposalMCP.mu.Unlock()
	raw, err := read(ctx, launch, w.sessionID, &result)
	w.proposalMCP.mu.Lock()
	l.planningCancel = nil
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if err := w.validateProposalLease(l); err != nil {
		return nil, err
	}
	if brokerLaunch(l) != launch {
		return nil, projectcontext.Changed("planning launch binding")
	}
	l.planning = result
	return raw, nil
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
		pointer, err := w.memoryBroker().PlanningLaunchContext(ctx, "", w.sessionID, false)
		if err != nil {
			return nil, err
		}
		text += "\n" + pointer
	}
	out, err := appendNativePlanningHiddenExact(provider, root, args, dir, text)
	if err != nil {
		w.recordAdapterLimitError(ctx, "", "native_planning_launch", err)
	}
	return out, err
}
