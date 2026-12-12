//go:build !governed

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/authz"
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
	if req.RequiresOwnerDecision() || (req.Kind == "read" && CredentialReadPath(req.Object)) {
		return authz.ErrDenied
	}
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
	state := ProposalReceiptState(outcome)
	reason := "canonical proposal outcome: " + outcome
	if state == "rejected" {
		if receipt, ok := s.runtime.LoadProposalRefusalReceipt(ctx, occurrence); ok {
			reason = redaction.RedactContent(receipt.Summary(), nil)
		}
	}
	return s.RecordProposalState(ctx, occurrence, state, reason)
}

// ProposalReceiptState is the MCP receipt state for a settled proposal
// journal outcome. An accepted proposal is never recorded as rejected: a
// memory or project-contract decision commits as "committed" (its receipt
// is already that state, so nothing more is recorded), and an answered or
// confirmed card counts as applied. A denial keeps its own state.
func ProposalReceiptState(outcome string) string {
	switch outcome {
	case "applied", "answered", "confirmed", "accepted":
		return "applied"
	case "committed", "denied":
		return outcome
	}
	return "rejected"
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

// MCPDecision is the strictly decoded answer to a launch-bound question.
type MCPDecision struct {
	Action string `json:"action"`
	ID     string `json:"id"`
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

// MCPProposalInput carries checked protocol data to the typed launch adapter.
type MCPProposalInput struct {
	// Context ends on caller cancellation or execution host shutdown.
	Context  context.Context
	Payload  json.RawMessage
	Action   string
	Decision *MCPDecision
}

// SubmitProposal owns protocol admission, replay and receipt reconciliation.
// Prepare validates the typed action before any journal write and returns its
// existing application path. The launch adapter holds its lease lock throughout.
func (s *MCPService) SubmitProposal(ctx context.Context, launch MCPLaunch, raw json.RawMessage, prepare func(MCPProposalInput) (func(string) error, error)) (json.RawMessage, error) {
	var args struct {
		SubmissionID string          `json:"submission_id"`
		Proposal     json.RawMessage `json:"proposal"`
	}
	if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
		return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, err)
	}
	if !validProposalID(args.SubmissionID) {
		return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, errors.New("invalid proposal submission"))
	}
	if len(args.Proposal) > proposalmcp.ProposalCap(args.Proposal) {
		return nil, innerLimit(proposalmcp.LimitKindProposal, len(args.Proposal), mcpProposalRefusal(marshal.RefusalCodeParseInvalid, errors.New("invalid proposal submission")))
	}
	id := s.Occurrence(ctx, launch, args.SubmissionID)
	if existing, err := s.store.MCPProposal(ctx, s.runtime.ProjectID(), id); err == nil {
		sum := sha256.Sum256(args.Proposal)
		if existing.Digest != hex.EncodeToString(sum[:]) {
			return nil, mcpProposalRefusal(marshal.RefusalCodeStaleBinding, errors.New("submission id binds another payload"))
		}
		// Opening a hosted question is idempotent by occurrence. Resume only
		// that local effect after an interrupted write; provider deliveries
		// and other applications remain uncertain and are never replayed.
		var action struct{ Action string }
		_ = json.Unmarshal(args.Proposal, &action)
		if existing.State != "admitted" && !(existing.State == "applying" && action.Action == "ask") {
			return s.ProposalReceipt(ctx, existing)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err := proposalmcp.ValidateProposal(args.Proposal); err != nil {
		return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, err)
	}
	var probe struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(args.Proposal, &probe); err != nil {
		return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, err)
	}
	input := MCPProposalInput{Context: ctx, Payload: args.Proposal, Action: probe.Action}
	if probe.Action == "decide" {
		var decision MCPDecision
		if err := proposalmcp.DecodeStrict(args.Proposal, &decision); err != nil {
			return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, err)
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(args.Proposal, &fields)
		if len(fields) != 4 || string(fields["allow"]) == "null" || fields["allow"] == nil || decision.ID == "" || strings.TrimSpace(decision.Reason) == "" || len(decision.Reason) > 500 || strings.ContainsFunc(decision.Reason, unicode.IsControl) {
			return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, errors.New("invalid decision: require exactly action=decide, nonempty id, boolean allow, and nonblank reason of at most 500 UTF-8 bytes with no control characters"))
		}
		input.Decision = &decision
	}
	apply, err := prepare(input)
	if err != nil {
		return nil, err
	}
	p, fresh, err := s.AdmitProposal(ctx, launch, args.SubmissionID, args.Proposal)
	if err != nil {
		return nil, err
	}
	if fresh || p.State == "admitted" || (p.State == "applying" && probe.Action == "ask") {
		if probe.Action == "intake" || probe.Action == "ask" || probe.Action == "requirements" || probe.Action == "goal" {
			if err := s.RecordProposalState(ctx, id, "applying", probe.Action+" application admitted"); err != nil {
				return nil, err
			}
		}
		if err := apply(id); err != nil {
			return nil, err
		}
		if input.Decision == nil {
			if err := s.ReconcileProposalOutcome(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	p, err = s.store.MCPProposal(ctx, s.runtime.ProjectID(), id)
	if err != nil {
		return nil, err
	}
	return s.ProposalReceipt(ctx, p)
}

// ValidateProposalMemory refuses a generic proposal that would bypass the
// checked memory submission and its separate decision.
func (s *MCPService) ValidateProposalMemory(ctx context.Context, id string) error {
	for _, rec := range s.runtime.ContinuationCandidates() {
		if rec.ID != id {
			continue
		}
		if _, err := s.store.MCPMemoryByRecordID(ctx, s.runtime.ProjectID(), rec.ID); err == nil {
			return mcpProposalRefusal(marshal.RefusalCodeUnauthorized, errors.New("broker memory requires its original checked submission and separate decision"))
		} else if !errors.Is(err, sql.ErrNoRows) {
			return errors.New("memory source journal unavailable")
		}
		return nil
	}
	return mcpProposalRefusal(marshal.RefusalCodeStaleBinding, errors.New("memory candidate does not exist in the live runtime"))
}

func mcpProposalRefusal(code string, err error) error {
	if _, ok := marshal.RefusalOf(err); ok {
		return err
	}
	next := "/marshal status"
	if code == marshal.RefusalCodeParseInvalid {
		next = "/marshal help"
	}
	return marshal.NewRefusalError(marshal.RefusalReceipt{Code: code, Effects: marshal.EffectsNone, NextCommands: []string{next}, Message: err.Error()}, err)
}
