//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/store"
)

// ErrMCPProposalSettled prevents a repeated decision from applying an occurrence twice.
var ErrMCPProposalSettled = errors.New("proposal receipt is not pending")

type MCPProposalReceipt struct {
	OccurrenceID string                   `json:"occurrence_id"`
	State        string                   `json:"state"`
	Reason       string                   `json:"reason,omitempty"`
	Code         string                   `json:"code,omitempty"`
	Blocker      *marshal.OperationHolder `json:"blocker,omitempty"`
	Effects      marshal.RefusalEffects   `json:"effects,omitempty"`
	NextCommands []string                 `json:"nextCommands,omitempty"`
	EscalationID string                   `json:"escalationId,omitempty"`
	Attempt      int                      `json:"attempt,omitempty"`
}

// ProposalReceipt projects canonical state and the shared refusal journal.
func (s *MCPService) ProposalReceipt(ctx context.Context, p store.MCPProposal) (json.RawMessage, error) {
	rec := MCPProposalReceipt{OccurrenceID: p.ID, State: p.State, Reason: p.Reason}
	receipt, ok := s.runtime.LoadProposalRefusalReceipt(ctx, p.ID)
	if !ok && p.State == "rejected" && p.Reason != "" {
		receipt, ok = marshal.ParseRefusalSummary(p.Reason)
	}
	if ok {
		rec.Code, rec.Blocker, rec.Effects = receipt.Code, receipt.Blocker, receipt.Effects
		rec.NextCommands, rec.EscalationID, rec.Attempt = receipt.NextCommands, receipt.EscalationID, receipt.Attempt
	}
	return json.Marshal(rec)
}

// BeginProposalApplication runs under the launch adapter's lease lock. The
// adapter retains that lock until FinishProposalApplication completes, so
// revocation cannot race admission or the canonical effect.
func (s *MCPService) BeginProposalApplication(ctx context.Context, launch MCPLaunch, req permission.Request) (store.MCPProposal, error) {
	p, err := s.store.MCPProposal(ctx, s.runtime.ProjectID(), req.SourceOccurrence)
	if err == nil && p.Launch == launch.ID && p.State != "admitted" && p.State != "answer_accepted" {
		return p, ErrMCPProposalSettled
	}
	if err != nil || p.Launch != launch.ID {
		return p, marshal.NewRefusalError(marshal.RefusalReceipt{Code: marshal.RefusalCodeStaleBinding, Message: "proposal receipt is not pending", Effects: marshal.EffectsNone, NextCommands: []string{"/marshal status"}}, errors.New("proposal receipt is not pending"))
	}
	err = s.store.SetMCPProposalState(ctx, s.runtime.ProjectID(), p.ID, "applying", "canonical application admitted")
	return p, err
}

// FinishProposalApplication preserves typed memory/contract commit receipts and
// settles the generic proposal journal after its canonical application.
func (s *MCPService) FinishProposalApplication(ctx context.Context, req permission.Request, p store.MCPProposal, allow bool, applyErr error, reason string) error {
	if (req.Kind == "memory" && req.ProposalID == p.ID) || req.Kind == "project-contract" {
		saved, err := s.store.MCPProposal(ctx, s.runtime.ProjectID(), p.ID)
		if err == nil && (saved.State == "committed" || saved.State == "applied" || saved.State == "denied") {
			return nil
		}
	}
	state := "denied"
	if allow {
		state = "applied"
	}
	if applyErr != nil {
		state = "rejected"
		reason = redaction.RedactContent(hideBriefProtocol(applyErr.Error()), nil)
		if receipt, ok := marshal.RefusalOf(applyErr); ok {
			receipt.Message = redaction.RedactContent(hideBriefProtocol(receipt.Message), nil)
			_ = s.runtime.SaveProposalRefusalReceipt(ctx, p.ID, receipt)
		}
	}
	err := s.store.SetMCPProposalState(ctx, s.runtime.ProjectID(), p.ID, state, reason)
	return errors.Join(err, s.store.ResolveMarshalProposal(ctx, s.runtime.ProjectID(), p.ID, state))
}
