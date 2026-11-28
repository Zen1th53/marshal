//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

type memoryMCPSource = app.MCPMemorySource
type memoryMCPSubmission = app.MCPMemorySubmission
type memoryMCPReceipt = app.MCPMemoryReceipt

func (w *Workspace) recoverBoundMCPMemory(record store.MarshalProposal) bool {
	if !strings.HasPrefix(record.ID, "mcp:") || w.store == nil || w.runtime == nil {
		return false
	}
	w.proposalMCP.mu.Lock()
	defer w.proposalMCP.mu.Unlock()
	l := w.proposalMCP.active
	if w.validateProposalLease(l) != nil {
		return false
	}
	if l.recoveryRefusals == nil {
		l.recoveryRefusals = map[string]bool{}
	}
	parsed, err := parseMarshalProposal(record.Line)
	return w.contractBroker(l).RecoverBoundMemory(record, brokerLaunch(l), parsed.id, err, l.recoveryRefusals, w.RecordActivity)
}
func (w *Workspace) memoryBroker() *app.MCPService {
	queue := w.queuePermissionChecked
	if w.executionHost != nil {
		queue = w.executionHost.QueuePermission
	}
	s := w.runtime.MCPService(queue)
	if w.runtime != nil {
		if control := w.controlSource(); control != nil {
			if authority, ok := control.Authority.(*runtimeControlAuthority); ok && authority.runtime == w.runtime {
				s.LocalControl = authority.localControl
			}
		}
	}
	return s
}
func brokerLaunch(l *proposalMCPLease) app.MCPLaunch {
	if l == nil {
		return app.MCPLaunch{}
	}
	return app.MCPLaunch{ID: l.id, Owner: l.owner, Provider: l.provider, Session: l.session}
}
func (w *Workspace) submitMemoryMCP(ctx context.Context, l *proposalMCPLease, raw json.RawMessage) (json.RawMessage, error) {
	return w.memoryBroker().SubmitMemory(ctx, brokerLaunch(l), raw)
}
func (w *Workspace) resumeMemoryMCP(ctx context.Context, l *proposalMCPLease, c store.MCPMemoryCandidate) (json.RawMessage, error) {
	return w.memoryBroker().ResumeMemory(ctx, brokerLaunch(l), c)
}
func (w *Workspace) encodeMemoryReceiptMCP(ctx context.Context, c store.MCPMemoryCandidate) (json.RawMessage, error) {
	return w.memoryBroker().MemoryReceipt(ctx, c)
}
func (w *Workspace) memoryReceiptMCP(ctx context.Context, l *proposalMCPLease, raw json.RawMessage) (json.RawMessage, error) {
	return w.memoryBroker().ReadMemoryReceipt(ctx, brokerLaunch(l), raw)
}
