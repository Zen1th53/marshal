//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/store"
)

type projectContractMCPReceipt = app.MCPProjectContractReceipt

func (w *Workspace) contractBroker(l *proposalMCPLease) *app.MCPService {
	s := w.memoryBroker()
	w.req.mu.Lock()
	var confirmed []string
	if w.req.confirmed != nil {
		confirmed = append(confirmed, w.req.confirmed[:]...)
	}
	w.req.mu.Unlock()
	runtime, sessionID := w.runtime, w.sessionID
	s.ContractRequirements = func(ctx context.Context) ([]string, error) {
		return runtime.ActiveContractRequirements(ctx, sessionID, confirmed)
	}

	s.PlanningContinue = func(id string, page int) (json.RawMessage, error) { return w.nativePlanningContinue(l, id, page) }
	s.PlanningRead = func(ctx context.Context) (json.RawMessage, error) { return w.readNativePlanningMCP(ctx, l) }
	s.PlanningAbort = func(id string) {
		if l.planning != nil && l.planning.readID == id {
			l.planning = nil
		}
	}
	s.ClearRecoveryRefusal = func(id string) { delete(l.recoveryRefusals, id) }
	s.RefreshGates = w.refreshGatesSoon
	return s
}
func (w *Workspace) projectContractMCP(ctx context.Context, l *proposalMCPLease, method string, raw json.RawMessage) (json.RawMessage, error) {
	return w.contractBroker(l).ProjectContract(ctx, brokerLaunch(l), method, raw)
}
func (w *Workspace) resumeProjectContractMCP(ctx context.Context, l *proposalMCPLease, p store.MCPProposal) (json.RawMessage, error) {
	return w.contractBroker(l).ResumeProjectContract(ctx, brokerLaunch(l), p)
}
func (w *Workspace) encodeProjectContractMCP(ctx context.Context, p store.MCPProposal) (json.RawMessage, error) {
	return w.memoryBroker().ProjectContractReceipt(ctx, p)
}
func (w *Workspace) projectContractReadPage(ctx context.Context, principal authz.Principal, accepted store.AcceptedProjectContract, after string, limit int) (json.RawMessage, error) {
	return w.memoryBroker().ProjectContractReadPage(ctx, principal, accepted, after, limit)
}

const projectContractPageBytes = 3072

func boundedProjectContractJSON(v any) (json.RawMessage, error) {
	return app.BoundedProjectContractJSON(v)
}
func redactProjectContractSubmission(sub *store.ProjectContractSubmission) error {
	return app.RedactProjectContractSubmission(sub)
}
func boundedArchitectureJSON(v any, narrower string) (json.RawMessage, error) {
	return app.BoundedArchitectureJSON(v, narrower)
}

// recordProjectContractInstruction binds an owner message from the bound live
// chat to the newest pending contract draft of the live MCP launch.
func (w *Workspace) recordProjectContractInstruction(ctx context.Context, session, ref, text string, at time.Time) (app.OperatorInstructionBinding, bool, error) {
	launch := w.proposalLaunchID()
	binding, fresh, err := app.OperatorInstructionBinding{}, false, error(store.ErrNoPendingProjectContract)
	if launch != "" {
		binding, fresh, err = w.runtime.RecordProjectContractOperatorInstruction(ctx, session, launch, ref, text, at)
	}
	if errors.Is(err, store.ErrNoPendingProjectContract) {
		// The project contract IS the accepted architecture and nothing is
		// pending: there is nothing to accept, which is not an error.
		if _, readErr := w.store.ReadAcceptedProjectContract(ctx, w.runtime.ProjectContractBinding()); readErr == nil {
			return app.OperatorInstructionBinding{}, false, nil
		}
	}
	return binding, fresh, err
}

func (w *Workspace) activeContractRequirements(ctx context.Context) ([]string, error) {
	w.req.mu.Lock()
	var confirmed []string
	if w.req.confirmed != nil {
		confirmed = append(confirmed, w.req.confirmed[:]...)
	}
	w.req.mu.Unlock()
	return w.runtime.ActiveContractRequirements(ctx, w.sessionID, confirmed)
}
