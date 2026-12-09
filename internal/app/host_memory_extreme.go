//go:build !governed

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/store"
)

// MCPLaunch is authenticated by the broker before dispatch. Request JSON never supplies it.
type MCPLaunch struct{ ID, Owner, Provider, Session string }

// MCPService handles canonical broker submissions against the runtime.
type MCPService struct {
	LocalControl         *LocalControl
	ContractRequirements func(context.Context) ([]string, error)
	PlanningContinue     func(string, int) (json.RawMessage, error)
	PlanningRead         func(context.Context) (json.RawMessage, error)
	PlanningAbort        func(string)
	ClearRecoveryRefusal func(string)
	RefreshGates         func()

	runtime         *Runtime
	store           *store.Store
	QueuePermission func(permission.Request) error
}

func (r *Runtime) MCPService(queue func(permission.Request) error) *MCPService {
	s := &MCPService{runtime: r, QueuePermission: queue}
	if r != nil {
		s.store = r.store
	}
	return s
}

// Historical source references are untrusted claims. Launch/provider/session
// identity is supplied only by the authenticated parent, never these fields.
type MCPMemorySource struct {
	Path       string `json:"path,omitempty"`
	Commit     string `json:"commit,omitempty"`
	Session    string `json:"session,omitempty"`
	ObservedAt string `json:"observed_at,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}
type MCPMemorySubmission struct {
	SubmissionID string            `json:"submission_id,omitempty"`
	ProjectID    string            `json:"project_id,omitempty"`
	Title        string            `json:"title"`
	Body         string            `json:"body"`
	Sources      []MCPMemorySource `json:"sources,omitempty"`
	// Corrects names a confirmed record this one corrects. It replaces that
	// record only when the owner confirms this one.
	Corrects string `json:"corrects,omitempty"`
	// Kind is the memory category: decision, requirement, preference,
	// architecture, done or note. Empty keeps the record uncategorised.
	Kind string `json:"kind,omitempty"`
}
type MCPMemoryReceipt struct {
	OccurrenceID  string `json:"occurrence_id"`
	MemoryID      string `json:"memory_id"`
	State         string `json:"state"`
	Persisted     bool   `json:"persisted"`
	Indexed       bool   `json:"indexed"`
	PayloadDigest string `json:"payload_digest"`
	ContentDigest string `json:"content_digest,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

func validProposalID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func occurrenceMCP(launch, submission string) string {
	sum := sha256.Sum256([]byte(launch + "\x00" + submission))
	return "mcp:" + hex.EncodeToString(sum[:])
}
func validMemoryMCPText(s string, limit int, multiline bool) bool {
	return len(s) > 0 && len(s) <= limit && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t')) })
}

// validateMemoryMCPArgs names the exact field that failed, so a caller that
// guessed a project id (or sent a malformed title) can correct it.
func validateMemoryMCPArgs(args MCPMemorySubmission, projectID string) error {
	switch {
	case args.ProjectID != "" && args.ProjectID != projectID:
		return fmt.Errorf("invalid memory project_id %q: memories are saved to the current project %q only; omit project_id", args.ProjectID, projectID)
	case !validMemoryMCPText(args.Title, model.MemoryTitleMaxBytes, false):
		return fmt.Errorf("invalid memory title: required, at most %d bytes, single line without control characters", model.MemoryTitleMaxBytes)
	case !validMemoryMCPText(args.Body, model.MemoryBodyMaxBytes, true):
		return fmt.Errorf("invalid memory body: required, at most %d bytes, no control characters other than newline and tab", model.MemoryBodyMaxBytes)
	case args.Kind != "" && !validMemoryKindArg(args.Kind):
		return fmt.Errorf("invalid memory kind %q: use decision, requirement, preference, architecture, done or note", args.Kind)
	case len(args.Sources) > 8:
		return errors.New("invalid memory sources: at most 8 entries")
	}
	return nil
}
func validMemoryKindArg(kind string) bool {
	_, ok := model.ParseMemoryCategory(kind)
	return ok
}

func (w *MCPService) SubmitMemory(ctx context.Context, l MCPLaunch, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) > proposalmcp.MaxFrameBytes {
		return nil, errors.New("memory submission too large")
	}
	var args MCPMemorySubmission
	if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
		return nil, errors.New("invalid memory JSON arguments")
	}
	args.Title, args.Body = strings.TrimSpace(args.Title), strings.TrimSpace(args.Body)
	if err := validateMemoryMCPArgs(args, w.runtime.ProjectID()); err != nil {
		return nil, err
	}
	for _, src := range args.Sources {
		for _, v := range []string{src.Path, src.Commit, src.Session, src.ObservedAt, src.SHA256} {
			if v != "" && !validMemoryMCPText(v, 512, false) {
				return nil, errors.New("invalid source reference")
			}
		}
		if src.ObservedAt != "" {
			if _, err := time.Parse(time.RFC3339, src.ObservedAt); err != nil {
				return nil, errors.New("invalid source observation time")
			}
		}
		if src.SHA256 != "" {
			if b, err := hex.DecodeString(src.SHA256); err != nil || len(b) != 32 {
				return nil, errors.New("invalid source digest")
			}
		}
	}
	args.Corrects = strings.TrimSpace(args.Corrects)
	if args.Corrects != "" {
		if err := w.runtime.checkMemoryCorrectionTarget(ctx, args.Corrects); err != nil {
			return nil, err
		}
	}
	// Stable semantic payload supports fresh-child/fresh-launch reconnect while
	// same-launch raw proposal methods continue to bind their exact bytes.
	// Kind is last and omitted when empty, so an uncategorised submission
	// keeps the digest it had before categories existed.
	data, err := json.Marshal(struct {
		Title, Body string
		Sources     []MCPMemorySource
		Kind        string `json:",omitempty"`
		Corrects    string `json:",omitempty"`
	}{args.Title, args.Body, args.Sources, args.Kind, args.Corrects})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	if args.SubmissionID == "" {
		args.SubmissionID = "memory-" + digest[:32]
	}
	if !validProposalID(args.SubmissionID) {
		return nil, errors.New("invalid memory submission id")
	}
	if err = w.store.InitMCPMemory(ctx); err != nil {
		return nil, err
	}
	id := occurrenceMCP(l.ID, args.SubmissionID)
	if old, e := w.store.MCPMemory(ctx, w.runtime.ProjectID(), id); e == nil {
		if old.PayloadDigest != digest {
			return nil, errors.New("submission key binds another memory payload")
		}
		return w.ResumeMemory(ctx, l, old)
	} else if !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	if old, e := w.store.FindMCPMemory(ctx, w.runtime.ProjectID(), args.SubmissionID, digest); e == nil && (old.State == "committed" || old.State == "applied") {
		return w.MemoryReceipt(ctx, old)
	} else if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	memorySum := sha256.Sum256([]byte(id))
	now := time.Now().UTC()
	category := model.MemoryCategory(args.Kind)
	rec := model.MemoryRecordV2{ID: "MEM-" + hex.EncodeToString(memorySum[:16]), ProjectID: w.runtime.ProjectID(), Kind: category.Kind(), Lifecycle: model.MemoryCandidate, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent, Title: args.Title, Body: args.Body, Scope: string(model.ScopeProject), ScopeID: w.runtime.ProjectID(), ObservedAt: now, IngestedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, SessionID: l.Session, Source: model.MemorySource{Kind: "live_mcp", Reference: l.Owner}, ExtMeta: map[string]any{"provider": l.Provider, "launch_id": l.ID, "source_claims": args.Sources, "payload_digest": digest, "canonical_project_root": w.runtime.ProjectRoot()}}
	if category != "" {
		rec.ExtMeta[model.MemoryExtMetaCategory] = string(category)
	}
	if args.Corrects != "" {
		rec.ExtMeta[memoryCorrectsKey] = args.Corrects
	}
	proposal, _ := json.Marshal(map[string]string{"action": "memory", "id": rec.ID})
	c, _, err := w.store.AdmitMCPMemory(ctx, w.runtime.ProjectID(), store.MCPProposal{ID: id, Launch: l.ID, Owner: l.Owner, Provider: l.Provider, Submission: args.SubmissionID, Payload: string(proposal)}, store.MCPMemoryCandidate{ImportKey: args.SubmissionID, PayloadDigest: digest, Record: rec})
	if err != nil {
		return nil, err
	}
	return w.ResumeMemory(ctx, l, c)
}
func (w *MCPService) ResumeMemory(ctx context.Context, l MCPLaunch, c store.MCPMemoryCandidate) (json.RawMessage, error) {
	if c.State == "admitted" {
		p, err := w.store.MCPProposal(ctx, w.runtime.ProjectID(), c.Occurrence)
		if err != nil {
			return nil, err
		}
		if p.Launch != l.ID {
			return nil, errors.New("pending memory belongs to another launch")
		}
		rec, err := w.runtime.RegisterMCPMemoryCandidate(ctx, c.Occurrence)
		if err != nil {
			return nil, err
		}
		req := MemoryPermissionRequest(rec)
		req.ProposalID = c.Occurrence
		req.Who = "Marshal"
		if err = w.queuePermission(req); err != nil {
			return nil, fmt.Errorf("memory candidate admitted but queue failed; retry same submission: %w", err)
		}
	}
	return w.MemoryReceipt(ctx, c)
}
func (w *MCPService) MemoryReceipt(ctx context.Context, c store.MCPMemoryCandidate) (json.RawMessage, error) {
	// Reconciliation uses committed canonical evidence; no approval or effect replay.
	if c.State == "committed" {
		if err := w.runtime.RepairMCPMemoryIndex(ctx, c.Occurrence); err == nil {
			c.State = "applied"
		}
	}
	r := MCPMemoryReceipt{OccurrenceID: c.Occurrence, MemoryID: c.Record.ID, State: c.State, PayloadDigest: c.PayloadDigest, Persisted: c.State == "committed" || c.State == "applied", Indexed: c.State == "applied"}
	if c.State == "admitted" || c.State == "applying" {
		r.State = "pending_permission"
		r.Reason = "queued for direct runtime application; no decision turn is needed, re-read this receipt"
	}
	if c.State == "committed" {
		r.Reason = "canonical memory retained; index repair pending"
	}
	if r.Persisted {
		rec, err := w.store.GetMemoryV2(ctx, w.runtime.ProjectID(), c.Record.ID)
		if err != nil {
			return nil, err
		}
		r.ContentDigest = rec.ContentDigest
	}
	return json.Marshal(r)
}
func (w *MCPService) ReadMemoryReceipt(ctx context.Context, l MCPLaunch, raw json.RawMessage) (json.RawMessage, error) {
	var args struct {
		SubmissionID string `json:"submission_id"`
	}
	if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
		return nil, errors.New("invalid memory JSON arguments")
	}
	if !validProposalID(args.SubmissionID) {
		return nil, errors.New("invalid submission id")
	}
	if err := w.store.InitMCPMemory(ctx); err != nil {
		return nil, err
	}
	c, err := w.store.MCPMemory(ctx, w.runtime.ProjectID(), occurrenceMCP(l.ID, args.SubmissionID))
	if errors.Is(err, sql.ErrNoRows) {
		c, err = w.store.FindMCPMemory(ctx, w.runtime.ProjectID(), args.SubmissionID, "")
	}
	if err != nil {
		return nil, err
	}
	return w.MemoryReceipt(ctx, c)
}

// RecoverBoundMemory reconciles a submission under a lease already validated by the caller.
func (w *MCPService) RecoverBoundMemory(record store.MarshalProposal, l MCPLaunch, parsedID string, parseErr error, refusals map[string]bool, note func(string)) bool {
	p, err := w.store.MCPProposal(context.Background(), w.runtime.ProjectID(), record.ID)
	if err != nil || p.Launch != l.ID || p.Owner != l.Owner || p.Provider != l.Provider {
		return false
	}
	sum := sha256.Sum256([]byte(p.Payload))
	if p.Digest != hex.EncodeToString(sum[:]) || record.Line != "MARSHAL_PROPOSAL "+p.Payload {
		return false
	}
	var action struct {
		Action string `json:"action"`
	}
	if json.Unmarshal([]byte(p.Payload), &action) != nil {
		return false
	}
	if action.Action == "decide" {
		// A model answer is consumed only through the exact live pending request.
		// Replaying its stored permission request would ask for a second answer.
		return true
	}
	if action.Action == "project-contract" {
		if p.State != "admitted" {
			return true
		}
		if refusals[record.ID] {
			return true
		}
		req, err := w.runtime.RegisterMCPProjectContract(context.Background(), p.ID)
		if err != nil {
			if refusals == nil {
				refusals = map[string]bool{}
			}
			refusals[record.ID] = true
			note("Live MCP project contract recovery refused: " + err.Error() + "; retry the checked submission after correcting the draft")
			return true
		}
		requestJSON, _ := json.Marshal(req)
		if record.RequestJSON != "" && record.RequestJSON != string(requestJSON) {
			if refusals == nil {
				refusals = map[string]bool{}
			}
			refusals[record.ID] = true
			note("Live MCP project contract recovery refused: exact request differs")
			return true
		}
		if _, err := w.ResumeProjectContract(context.Background(), l, p); err != nil && stillAdmitted(w, record.ID) {
			// A draft withdrawn meanwhile (the owner closed its run) is
			// not pending: nothing to retry, nothing to say.
			note("Live MCP project contract recovery pending; retry the checked submission")
		}
		return true
	}
	if action.Action != "memory" {
		return false
	}
	c, err := w.store.MCPMemory(context.Background(), w.runtime.ProjectID(), record.ID)

	if err != nil || parseErr != nil || parsedID != c.Record.ID || c.Record.ProjectID != w.runtime.ProjectID() || c.Record.Source.Kind != "live_mcp" || c.Record.Source.Reference != l.Owner || c.Record.SessionID != l.Session || c.Record.ExtMeta["launch_id"] != l.ID || c.Record.ExtMeta["provider"] != l.Provider || c.Record.ExtMeta["canonical_project_root"] != w.runtime.ProjectRoot() {
		note("Live MCP memory recovery refused: source snapshot differs")
		return true
	}
	req := MemoryPermissionRequest(c.Record)
	req.ProposalID, req.SourceOccurrence, req.SourceLaunch, req.Who = p.ID, p.ID, l.ID, "Marshal"
	requestJSON, _ := json.Marshal(req)
	if record.RequestJSON != "" && record.RequestJSON != string(requestJSON) {
		note("Live MCP memory recovery refused: bound request differs")
		return true
	}
	if _, err := w.ResumeMemory(context.Background(), l, c); err != nil {
		note("Live MCP memory recovery pending; checked submission retry required")
	}
	return true
}

func (w *MCPService) Occurrence(ctx context.Context, l MCPLaunch, submission string) string {
	if w.store != nil {
		if p, err := w.store.MCPProposalBySubmission(ctx, w.runtime.ProjectID(), l.ID, submission); err == nil {
			return p.ID
		}
	}
	return occurrenceMCP(l.ID, submission)
}

func (w *MCPService) queuePermission(req permission.Request) error {
	if w.QueuePermission == nil {
		return model.ErrUnavailable
	}
	return w.QueuePermission(req)
}

// stillAdmitted reports whether the proposal still waits to be applied; a
// failed read counts as waiting, so a real failure is still reported.
func stillAdmitted(w *MCPService, id string) bool {
	p, err := w.store.MCPProposal(context.Background(), w.runtime.ProjectID(), id)
	return err != nil || p.State == "admitted"
}
