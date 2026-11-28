//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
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

// AdmitProposal journals an already parsed submission under the authenticated
// launch. The caller holds the lease lock through validation and admission.
func (s *MCPService) AdmitProposal(ctx context.Context, launch MCPLaunch, submission string, payload json.RawMessage) (store.MCPProposal, bool, error) {
	return s.store.AdmitMCPProposal(ctx, s.runtime.ProjectID(), store.MCPProposal{
		ID: s.Occurrence(ctx, launch, submission), Launch: launch.ID,
		Owner: launch.Owner, Provider: launch.Provider, Submission: submission,
		Payload: string(payload),
	})
}

// AcceptProposalDecision preserves the exact reviewed permission and its key.
// The caller serializes the pending question and lease against replacement.
func (s *MCPService) AcceptProposalDecision(ctx context.Context, launch MCPLaunch, occurrence string, req permission.Request) error {
	p, err := s.store.MCPProposal(ctx, s.runtime.ProjectID(), occurrence)
	if err != nil {
		return err
	}
	if p.Launch != launch.ID || p.Owner != launch.Owner || p.Provider != launch.Provider {
		return model.ErrConflict
	}
	req.SourceLaunch, req.SourceOccurrence = launch.ID, occurrence
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return s.store.AcceptMCPDecision(ctx, s.runtime.ProjectID(), occurrence, string(raw), req.Key())
}

// RecordProposalState keeps canonical proposal transitions in the host service.
func (s *MCPService) RecordProposalState(ctx context.Context, occurrence, state, reason string) error {
	return s.store.SetMCPProposalState(ctx, s.runtime.ProjectID(), occurrence, state, reason)
}

// ReconcileProposalOutcome projects the application journal into the MCP receipt.
func (s *MCPService) ReconcileProposalOutcome(ctx context.Context, occurrence string) error {
	outcome, err := s.store.MCPProposalLegacyOutcome(ctx, s.runtime.ProjectID(), occurrence)
	if err != nil || outcome == "" {
		return err
	}
	state := "rejected"
	if outcome == "applied" {
		state = "applied"
	}
	reason := "canonical proposal outcome: " + outcome
	if state == "rejected" {
		if receipt, ok := s.runtime.LoadProposalRefusalReceipt(ctx, occurrence); ok {
			reason = redaction.RedactContent(receipt.Summary(), nil)
		}
	}
	return s.RecordProposalState(ctx, occurrence, state, reason)
}

// ReadProposalReceipt resolves the durable submission identity, including a
// submission carried to this launch by the existing restart reconciliation.
func (s *MCPService) ReadProposalReceipt(ctx context.Context, launch MCPLaunch, raw json.RawMessage) (json.RawMessage, error) {
	var args struct {
		SubmissionID string `json:"submission_id"`
	}
	if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
		return nil, err
	}
	if !validProposalID(args.SubmissionID) {
		err := errors.New("invalid submission id")
		return nil, marshal.NewRefusalError(marshal.RefusalReceipt{Code: marshal.RefusalCodeParseInvalid, Effects: marshal.EffectsNone, NextCommands: []string{"/marshal help"}, Message: err.Error()}, err)
	}
	p, err := s.store.MCPProposal(ctx, s.runtime.ProjectID(), s.Occurrence(ctx, launch, args.SubmissionID))
	if err != nil {
		return nil, err
	}
	return s.ProposalReceipt(ctx, p)
}
