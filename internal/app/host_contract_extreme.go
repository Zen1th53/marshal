//go:build !governed

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/store"
)

type MCPProjectContractReceipt struct {
	OccurrenceID string                     `json:"occurrence_id"`
	State        string                     `json:"state"`
	Accepted     bool                       `json:"accepted"`
	Current      bool                       `json:"current"`
	Contract     projectcontext.ContractRef `json:"contract"`
	Reason       string                     `json:"reason,omitempty"`
	// Compiled says what Marshal wrote into the draft from the code. Only
	// the answer to the submission that was compiled carries it.
	Compiled *MCPContractCompilation `json:"compiled,omitempty"`
}

// MCPContractCompilation is the difference between what a draft typed and
// what Marshal extracted, as the submit answer states it. Each list is a
// count and its first entries ("from -> to").
type MCPContractCompilation struct {
	Note         string `json:"note"`
	Status       string `json:"status"`
	Dependencies int    `json:"dependencies"`
	// Added are dependencies the code has and the draft did not type.
	Added      int      `json:"added"`
	AddedFirst []string `json:"added_first,omitempty"`
	// Dropped are dependencies the draft typed with no import behind them.
	Dropped      int      `json:"dropped"`
	DroppedFirst []string `json:"dropped_first,omitempty"`
	// Planned are planned dependencies kept; Built are planned ones the
	// code now has, which became dependencies.
	Planned      int      `json:"planned"`
	PlannedFirst []string `json:"planned_first,omitempty"`
	Built        int      `json:"built"`
	BuiltFirst   []string `json:"built_first,omitempty"`
	// Unknown counts what the check could not decide, by kind.
	Unknown map[string]int `json:"unknown,omitempty"`
}

// projectContractDraftDigest identifies a draft as it was submitted: the
// hash of its JSON with keys in order and no insignificant space, so the same
// draft sent again has the same digest however it was laid out.
func projectContractDraftDigest(raw json.RawMessage) string {
	var value any
	normal := []byte(raw)
	if err := json.Unmarshal(raw, &value); err == nil {
		if again, err := json.Marshal(value); err == nil {
			normal = again
		}
	}
	sum := sha256.Sum256(normal)
	return "sha256:" + hex.EncodeToString(sum[:])
}

const contractCompilationNote = "Marshal wrote the dependencies, one import connection for each, the source-file counts and the snapshot digest from the code. Dependencies and import connections in the draft were replaced; the connections you stated are kept as runtime connections. A dropped dependency has no import in the code: if the goal's work will add that use, state it in the component's planned_dependencies."

// receiptWithCompilation adds the compilation to a submit receipt, with as
// many first entries of each list as the answer's page bound leaves room for.
func receiptWithCompilation(receipt json.RawMessage, c archconform.Compilation) (json.RawMessage, error) {
	var r MCPProjectContractReceipt
	if err := json.Unmarshal(receipt, &r); err != nil {
		return nil, err
	}
	first := func(pairs []archconform.Pair, n int) []string {
		out := make([]string, 0, min(n, len(pairs)))
		for _, p := range pairs[:min(n, len(pairs))] {
			out = append(out, p.String())
		}
		return out
	}
	for n := 6; ; n-- {
		r.Compiled = &MCPContractCompilation{Note: contractCompilationNote, Status: string(c.Report.Status), Dependencies: c.Dependencies,
			Added: len(c.Added), AddedFirst: first(c.Added, n), Dropped: len(c.Dropped), DroppedFirst: first(c.Dropped, n),
			Planned: len(c.Planned), PlannedFirst: first(c.Planned, n), Built: len(c.Built), BuiltFirst: first(c.Built, n)}
		if len(c.Report.UnknownCounts) > 0 && n >= 0 {
			r.Compiled.Unknown = c.Report.UnknownCounts
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		if len(raw) <= projectContractPageBytes {
			return raw, nil
		}
		if n < 0 {
			// The counts alone do not fit beside an unusually long
			// receipt: the receipt itself is the answer.
			return receipt, nil
		}
	}
}

// Parent invocation holds proposalMCP.mu and has authenticated the native lease.
// Incoming JSON supplies data only; launch/actor/project are derived here.
func (w *MCPService) ProjectContract(ctx context.Context, l MCPLaunch, method string, raw json.RawMessage) (json.RawMessage, error) {
	switch method {
	case "project_contract_context":
		var args struct {
			ReadID string `json:"read_id,omitempty"`
			Page   int    `json:"page,omitempty"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		if args.ReadID != "" || args.Page != 0 {
			return w.PlanningContinue(args.ReadID, args.Page)
		}
		return w.PlanningRead(ctx)
	case "project_contract_context_abort":
		var args struct {
			ReadID string `json:"read_id"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		if !validProposalID(args.ReadID) {
			return nil, model.ErrInvalid
		}
		w.PlanningAbort(args.ReadID)
		return json.RawMessage(`{}`), nil
	case "project_contract_submit":
		var args struct {
			SubmissionID string          `json:"submission_id"`
			Proposal     json.RawMessage `json:"proposal"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		if !validProposalID(args.SubmissionID) {
			return nil, projectcontext.ErrBudget
		}
		if len(args.Proposal) > projectcontext.MaximumContractSubmissionBytes {
			return nil, innerLimit(proposalmcp.LimitKindContract, len(args.Proposal), projectcontext.ErrBudget)
		}
		// The shape is checked first, so a mistyped, missing or unknown field
		// is named by its path before any content or coverage rule runs.
		if err := proposalmcp.ValidateContractSubmission(args.Proposal); err != nil {
			return nil, fmt.Errorf("%w: %v", projectcontext.ErrInvalid, err)
		}
		var sub store.ProjectContractSubmission
		if err := proposalmcp.DecodeStrict(args.Proposal, &sub); err != nil {
			return nil, err
		}
		// The chat can only draft for the project it runs in, so a draft that
		// leaves contract.project out is bound here. A draft naming another
		// project is refused with that reason: calling it a change sent the
		// Marshal round a read-and-retry loop that could never succeed.
		binding := w.runtime.ProjectContractBinding()
		if sub.Contract.Project == (projectcontext.ProjectBinding{}) {
			sub.Contract.Project = binding
		}
		if sub.Contract.Project != binding {
			return nil, fmt.Errorf("%w: proposal.contract.project: must be {\"canonical_id\":%q,\"storage_id\":%q}, the project in marshal_project_contract_inventory, or be left out", projectcontext.ErrInvalid, binding.CanonicalID, binding.StorageID)
		}
		// The same submission sent again answers with its durable outcome:
		// nothing is compiled, journaled or queued a second time. It is
		// recognised by the draft as it was typed, since the journaled
		// draft carries the facts Marshal wrote into it.
		sub.IntegrationCommit = "" // Only the runtime-generated revision binds an integration commit.
		sub.DraftDigest = projectContractDraftDigest(args.Proposal)
		if earlier, err := w.store.MCPProposal(ctx, w.runtime.ProjectID(), w.Occurrence(ctx, l, args.SubmissionID)); err == nil {
			var journaled store.ProjectContractSubmission
			if json.Unmarshal([]byte(earlier.Payload), &journaled) == nil && journaled.DraftDigest == sub.DraftDigest {
				return w.ResumeProjectContract(ctx, l, earlier)
			}
		}
		// Every new draft has explicit dependency allow-lists and is held
		// to the exact rules: a part may use exactly the parts its
		// dependencies name.
		sub.Contract = w.runtime.ExplicitDependencyDraft(ctx, sub.Contract)
		// A secret in the draft is removed before the draft is journaled, so
		// registration never refuses it and the secret is never kept.
		if err := RedactProjectContractSubmission(&sub); err != nil {
			return nil, err
		}
		// Content before coverage: blank responsibilities and undescribed
		// connections, then whether the owner can open the draft, and only
		// then whether the requirements are covered.
		if err := ValidateContractQuality(sub.Contract, nil); err != nil {
			return nil, fmt.Errorf("%w: %v", model.ErrInvalid, err)
		}
		// Marshal writes the structural facts itself, from the code as it
		// is on disk: the dependencies, one import connection for each,
		// the source-file counts and the snapshot they were read from.
		// What the draft typed for them is replaced. This composes the
		// draft; it refuses nothing by itself.
		compiled, compilation, err := w.runtime.CompileProjectContractDraft(ctx, sub.Contract)
		if err != nil {
			return nil, err
		}
		sub.Contract = compiled
		if compilation != nil {
			// A name copied from the code is redacted like any other text.
			if err := RedactProjectContractSubmission(&sub); err != nil {
				return nil, err
			}
			payload, err := json.Marshal(sub)
			if err != nil {
				return nil, err
			}
			if err := compilation.TooLarge(len(payload), projectcontext.MaximumContractSubmissionBytes); err != nil {
				return nil, innerLimit(proposalmcp.LimitKindContract, len(payload), fmt.Errorf("%w: %v", projectcontext.ErrBudget, err))
			}
		}
		// Refuse now, with the reason, what the owner could not open later.
		if err := ValidateContractDrawable(sub.Contract); err != nil {
			return nil, fmt.Errorf("%w: %v", model.ErrInvalid, err)
		}
		if w.ContractRequirements == nil {
			return nil, model.ErrUnavailable
		}
		requirements, err := w.ContractRequirements(ctx)
		if err != nil {
			return nil, fmt.Errorf("cannot check architecture coverage: %w; retry submission", err)
		}
		if err := ValidateContractQuality(sub.Contract, requirements); err != nil {
			return nil, fmt.Errorf("%w: %v", model.ErrInvalid, err)
		}
		// Whole-project revision rules: the next revision keeps every accepted
		// component, and a first contract describes the whole project.
		if err := w.runtime.ValidateCompiledProjectContract(ctx, sub.Contract, compilation); err != nil {
			return nil, err
		}
		p, _, err := w.store.AdmitMCPProjectContract(ctx, store.MCPProposal{ID: w.Occurrence(ctx, l, args.SubmissionID), Launch: l.ID, Owner: l.Owner, Provider: l.Provider, Submission: args.SubmissionID}, sub)
		if err != nil {
			return nil, ExplainProjectContractSubmission(sub, err)
		}
		receipt, err := w.ResumeProjectContract(ctx, l, p)
		if err != nil || compilation == nil {
			return receipt, err
		}
		return receiptWithCompilation(receipt, *compilation)
	case "project_contract_receipt":
		var args struct {
			SubmissionID string `json:"submission_id"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		if !validProposalID(args.SubmissionID) {
			return nil, model.ErrInvalid
		}
		p, err := w.store.MCPProposal(ctx, w.runtime.ProjectID(), w.Occurrence(ctx, l, args.SubmissionID))
		if err != nil {
			return nil, err
		}
		return w.ProjectContractReceipt(ctx, p)
	case "project_contract_at_commit":
		var args struct {
			Commit    string `json:"commit,omitempty"`
			Component string `json:"component,omitempty"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		at, err := w.runtime.ArchitectureAtCommit(ctx, args.Commit, args.Component)
		if err != nil {
			return nil, err
		}
		return BoundedArchitectureJSON(at, "pass component to read one part and the parts inside it")
	case "project_contract_history":
		var args struct {
			Component string `json:"component,omitempty"`
			Limit     int    `json:"limit,omitempty"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		if args.Limit < 1 {
			args.Limit = 20
		}
		history, err := w.runtime.ArchitectureHistory(ctx, args.Component, min(args.Limit, 200))
		if err != nil {
			return nil, err
		}
		return BoundedArchitectureJSON(map[string]any{"bindings": history}, "reduce limit")
	case "project_contract_conformance":
		var args struct {
			Commit string `json:"commit,omitempty"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		report, err := w.runtime.ArchitectureConformance(ctx, args.Commit)
		if err != nil {
			return nil, err
		}
		return boundedConformanceJSON(report)
	case "project_contract_inventory", "project_contract_read":
		var args struct {
			After  string `json:"after,omitempty"`
			Limit  int    `json:"limit,omitempty"`
			Cursor string `json:"cursor,omitempty"`
		}
		if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
			return nil, err
		}
		// The page size only shapes inspection paging; completeness is still
		// proven by the digest and the cursor. A missing, zero or negative
		// limit reads as the default page and a larger one as the largest, so
		// the page size a model naturally asks for is never a failed call.
		if method == "project_contract_inventory" {
			// One page carries a full eligible-memory classification batch.
			if args.Limit < 1 {
				args.Limit = projectcontext.InventoryPageMaximum
			}
			args.Limit = min(args.Limit, projectcontext.InventoryPageMaximum)
		} else {
			if args.Limit < 1 {
				args.Limit = 4
			}
			args.Limit = min(args.Limit, 8)
		}
		if len(args.After) > 256 || strings.ContainsRune(args.After, 0) {
			return nil, fmt.Errorf("%w: after must be empty or the next_after_id from the previous page", model.ErrInvalid)
		}
		if args.Cursor != "" && (method != "project_contract_read" || args.After != "") {
			return nil, fmt.Errorf("%w: cursor is only for project contract reads without after", model.ErrInvalid)
		}
		if w.LocalControl == nil || w.LocalControl.runtime != w.runtime {
			return nil, model.ErrUnavailable
		}
		ownerContext := w.LocalControl.Context(ctx)
		principal := authz.Principal{ID: l.Owner, Role: authz.Role{Name: "marshal", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
		// A page too large for the wire is read again with fewer items at the
		// same revision, so the reader gets a smaller complete page and its
		// cursor instead of a refusal; only one item that cannot fit refuses.
		if method == "project_contract_inventory" {
			for {
				page, err := w.runtime.InspectProjectContractInventory(ownerContext, principal, args.After, args.Limit)
				if err != nil {
					return nil, err
				}
				raw, err := BoundedProjectContractInventoryJSON(page)
				if !errors.Is(err, projectcontext.ErrBudget) || args.Limit == 1 {
					return raw, err
				}
				args.Limit /= 2
			}
		}
		accepted, err := w.store.ReadAcceptedProjectContract(ctx, w.runtime.ProjectContractBinding())
		if errors.Is(err, projectcontext.ErrReviewPending) && method == "project_contract_read" && args.Cursor == "" && args.After == "" {
			manual, modeErr := w.runtime.ManualWorkMode(ctx)
			if modeErr != nil {
				return nil, modeErr
			}
			if manual {
				return w.manualPlanningContext(ownerContext)
			}
		}
		if err != nil {
			return nil, err
		}
		// This is current accepted architecture inspection, not a qualified
		// execution packet. Reference bodies are retrieved separately through
		// authorized exact memory reads and ALL applicable refs enter admission.
		if args.Cursor != "" {
			return w.projectContractFragment(ownerContext, principal, accepted, args.Cursor)
		}
		return w.ProjectContractReadPage(ownerContext, principal, accepted, args.After, args.Limit)
	default:
		return nil, errors.New("unknown project contract method")
	}
}

// manualPlanningContext is a read of optional planning material. It grants
// no admission to an Auto plan and works before any planning stage has run.
func (w *MCPService) manualPlanningContext(ctx context.Context) (json.RawMessage, error) {
	reply := struct {
		State        string          `json:"state"`
		GoalID       string          `json:"goal_id,omitempty"`
		GoalRevision int64           `json:"goal_revision,omitempty"`
		Architecture json.RawMessage `json:"architecture,omitempty"`
		Next         string          `json:"next"`
	}{
		State: "manual",
		Next:  "Manual stages run on the owner's request. An accepted architecture or project contract is optional.",
	}
	goal, err := w.runtime.ManualGoal(ctx)
	if errors.Is(err, model.ErrGoalNotFound) {
		return BoundedProjectContractJSON(reply)
	}
	if err != nil {
		return nil, err
	}
	reply.GoalID, reply.GoalRevision = goal.ID, goal.Revision
	reply.Architecture, err = w.runtime.manualAcceptedArchitecture(goal)
	if err != nil {
		return nil, err
	}
	raw, err := BoundedProjectContractJSON(reply)
	if !errors.Is(err, projectcontext.ErrBudget) {
		return raw, err
	}
	reply.Architecture = nil
	reply.Next += " The accepted Manual architecture is available on the Board."
	return BoundedProjectContractJSON(reply)
}

// ProjectContractReadPage preserves reference paging when the architecture fits.
func (w *MCPService) ProjectContractReadPage(ownerContext context.Context, principal authz.Principal, accepted store.AcceptedProjectContract, after string, limit int) (json.RawMessage, error) {
	contract := accepted.Contract
	for limit = max(limit, 1); ; limit /= 2 {
		refs, err := w.inspectContractReferences(ownerContext, principal, accepted.Contract.Required, after, limit+1)
		if err != nil {
			return nil, err
		}
		next := ""
		if len(refs) > limit {
			next = refs[limit-1].ID
			refs = refs[:limit]
		}
		contract.Required = refs
		raw, err := json.Marshal(struct {
			Contract  projectcontext.Contract `json:"contract"`
			Version   int64                   `json:"version"`
			Digest    string                  `json:"digest"`
			Next      string                  `json:"next_after_id,omitempty"`
			Qualified bool                    `json:"qualified"`
		}{contract, accepted.Version, accepted.Digest, next, false})
		if err != nil || contractReadPageFits(raw) {
			return raw, err
		}
		if limit == 1 {
			return w.projectContractFragment(ownerContext, principal, accepted, "")
		}
	}
}

func (w *MCPService) inspectContractReferences(ownerContext context.Context, principal authz.Principal, all []projectcontext.MemoryRef, after string, limit int) ([]projectcontext.MemoryRef, error) {
	refs := []projectcontext.MemoryRef{}
	for _, ref := range all {
		if ref.ID <= after {
			continue
		}
		// The contract is owner inspection; an inaccessible private reference
		// must not disclose even its existence to this native reader.
		if ref.ProjectID != w.runtime.ProjectID() {
			return nil, projectcontext.Changed("project_contract_mcp_extreme.go:143")
		}
		if _, readErr := w.runtime.InspectProjectContractMemory(ownerContext, principal, ref.ID); readErr != nil {
			if errors.Is(readErr, authz.ErrUnauthorized) {
				continue
			}
			return nil, readErr
		}
		refs = append(refs, ref)
		if len(refs) == limit {
			break
		}
	}
	return refs, nil
}

func contractReadPageFits(raw []byte) bool {
	// The MCP result carries the page as JSON text. Reserve 256 bytes for
	// framing (including a 128-byte encoded ID); MCP checks the actual ID.
	escaped, _ := json.Marshal(string(raw))
	return len(raw) <= projectContractPageBytes && len(escaped) <= 4096-256
}

// projectContractFragment pages the exact inspection JSON, including oversized
// individual fields. The cursor binds the offset to the visible contract, so
// a revision or reference access change cannot splice two different reads.
func (w *MCPService) projectContractFragment(ctx context.Context, principal authz.Principal, accepted store.AcceptedProjectContract, cursor string) (json.RawMessage, error) {
	contract := accepted.Contract
	refs, err := w.inspectContractReferences(ctx, principal, contract.Required, "", 0)
	if err != nil {
		return nil, err
	}
	contract.Required = refs
	data, err := json.Marshal(contract)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%x", sha256.Sum256(data))
	start := 0
	if cursor != "" {
		hash, offset, _ := strings.Cut(cursor, ":")
		if hash != key {
			return nil, fmt.Errorf("%w: contract inspection changed; restart without a cursor", projectcontext.ErrChanged)
		}
		start, err = strconv.Atoi(offset)
		if err != nil || start <= 0 || start >= len(data) || !utf8.RuneStart(data[start]) {
			return nil, fmt.Errorf("%w: use the next_cursor from the previous contract page", model.ErrInvalid)
		}
	}
	page := struct {
		ContractJSON string `json:"contract_json"`
		Version      int64  `json:"version"`
		Digest       string `json:"digest"`
		Next         string `json:"next_cursor,omitempty"`
		Qualified    bool   `json:"qualified"`
	}{Version: accepted.Version, Digest: accepted.Digest}
	for size := projectContractPageBytes; size >= utf8.UTFMax; size /= 2 {
		end := min(start+size, len(data))
		for end < len(data) && !utf8.RuneStart(data[end]) {
			end--
		}
		page.ContractJSON, page.Next = string(data[start:end]), ""
		if end < len(data) {
			page.Next = key + ":" + strconv.Itoa(end)
		}
		raw, err := json.Marshal(page)
		if err != nil || contractReadPageFits(raw) {
			return raw, err
		}
	}
	return nil, fmt.Errorf("%w: contract inspection metadata exceeds the page budget", projectcontext.ErrBudget)
}

// projectContractPageBytes bounds one local inspection page; the JSON-RPC
// envelope around it stays inside the 4 KiB contract wire bound.
const projectContractPageBytes = 3072

func BoundedProjectContractJSON(v any) (json.RawMessage, error) {
	return boundedProjectContractJSON(v, projectContractPageBytes)
}

// BoundedProjectContractInventoryJSON bounds one inventory page; a page of
// projectcontext.InventoryPageMaximum entries fits its larger byte cap.
func BoundedProjectContractInventoryJSON(v any) (json.RawMessage, error) {
	return boundedProjectContractJSON(v, projectcontext.InventoryPageBytes)
}

func boundedProjectContractJSON(v any, bound int) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// Bound the local inspection projection. The MCP child MUST separately
	// measure the entire escaped JSON-RPC response, including its actual ID.
	if len(raw) > bound {
		return nil, model.NewLimitError(
			fmt.Errorf("%w: inspection page is too large; reduce limit (%d bytes, page bound %d)", projectcontext.ErrBudget, len(raw), bound),
			model.Limit{
				Kind:        "contract_page",
				Subject:     "project contract inspection page",
				ActualBytes: int64(len(raw)),
				CapBytes:    int64(bound),
				Action:      "Read a smaller page of the same revision: pass a lower limit, or a component, and continue with the returned cursor.",
			},
		)
	}
	return raw, nil
}

func (w *MCPService) ResumeProjectContract(ctx context.Context, l MCPLaunch, p store.MCPProposal) (json.RawMessage, error) {
	if p.Launch != l.ID || p.Owner != l.Owner || p.Provider != l.Provider {
		return nil, projectcontext.Changed("project_contract_mcp_extreme.go:184")
	}
	if p.State == "admitted" {
		if w.ClearRecoveryRefusal != nil {
			w.ClearRecoveryRefusal(p.ID)
		} // Explicit retries may recover after the project changes.
		req, err := w.runtime.RegisterMCPProjectContract(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if err = w.queuePermission(req); err != nil {
			return nil, fmt.Errorf("contract admitted; retry the same submission to queue Decision: %w", err)
		}
		// The Board shows the draft as the owner's gate at once.
		if w.RefreshGates != nil {
			w.RefreshGates()
		}
	}
	return w.ProjectContractReceipt(ctx, p)
}

func (w *MCPService) ProjectContractReceipt(ctx context.Context, p store.MCPProposal) (json.RawMessage, error) {
	var sub store.ProjectContractSubmission
	if err := proposalmcp.DecodeStrict(json.RawMessage(p.Payload), &sub); err != nil {
		return nil, err
	}
	if sub.Action != "project-contract" || sub.Contract.Project != w.runtime.ProjectContractBinding() {
		return nil, projectcontext.Changed("project_contract_mcp_extreme.go:204")
	}
	digest, err := sub.Contract.CanonicalDigest()
	if err != nil {
		return nil, err
	}
	r := MCPProjectContractReceipt{OccurrenceID: p.ID, State: p.State, Contract: projectcontext.ContractRef{ID: sub.Contract.ID, Revision: sub.Contract.Revision, Digest: digest}, Reason: p.Reason}
	if p.State == "admitted" {
		r.State = "pending_permission"
	}
	if p.State == "committed" || p.State == "applied" {
		accepted, readErr := w.store.ReadAcceptedProjectContract(ctx, sub.Contract.Project)
		if readErr != nil {
			return nil, readErr
		}
		r.Accepted = true
		r.Current = accepted.Contract.ID == r.Contract.ID && accepted.Version == r.Contract.Revision && accepted.Digest == r.Contract.Digest
	}
	return BoundedProjectContractJSON(r)
}

// redactProjectContractSubmission removes any secret from a contract draft
// (Extreme never refuses work for one). The draft keeps redaction.Marker where
// the value was; the value itself is never kept.
func RedactProjectContractSubmission(sub *store.ProjectContractSubmission) error {
	raw, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	out, r, err := security.NewFirewall(security.FirewallConfig{}).AdmitJSON(raw)
	if err != nil || !r.Applied() {
		return err
	}
	var clean store.ProjectContractSubmission
	if err := proposalmcp.DecodeStrict(out, &clean); err != nil {
		return err
	}
	*sub = clean
	return nil
}

// boundedArchitectureJSON bounds an architecture answer below the proposal
// transport's frame, with room for the JSON-RPC envelope.
func BoundedArchitectureJSON(v any, narrower string) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(raw) > 10<<10 { // escaped inside the tool result it stays under 16 KiB
		return nil, fmt.Errorf("%w: the answer is too large; %s", projectcontext.ErrBudget, narrower)
	}
	return raw, nil
}

func innerLimit(kind string, actual int, base error) error {
	limit := model.Limit{Kind: kind, Subject: "proposal", ActualBytes: int64(actual), CapBytes: proposalmcp.MaxProposalBytes, Action: proposalmcp.ProposalLimitAction}
	if kind == proposalmcp.LimitKindContract {
		limit.CapBytes, limit.Action = proposalmcp.MaxContractProposalBytes, proposalmcp.ContractLimitAction
	}
	return model.NewLimitError(base, limit)
}

// activeContractRequirements uses the same requirements as the Marshal handoff:
// active goal criteria, confirmed goal scope and constraints, and every filled
// line of the confirmed requirements card. Read failures must not skip coverage.
func (w *Runtime) ActiveContractRequirements(ctx context.Context, sessionID string, confirmed []string) ([]string, error) {
	var reqs []string
	if w != nil && w.store != nil && sessionID != "" {
		goal, err := w.store.GetActiveGoalContract(ctx, sessionID)
		if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
			return nil, err
		}
		if err == nil && goal.Confirmation != model.ConfirmationCancelled {
			term, err := w.store.GetGoalTermination(ctx, sessionID, goal.ID, goal.Revision)
			if err != nil && !errors.Is(err, model.ErrNotFound) {
				return nil, err
			}
			if term != nil {
				if term.State == model.StateSuccess || term.State == model.StateCancelled {
					return nil, nil
				}
			}
			reqs = append(reqs, goal.SuccessCriteria...)
			if goal.Confirmation.Settled() {
				reqs = append(reqs, goal.Scope...)
				for _, c := range goal.Constraints {
					reqs = append(reqs, c.Text)
				}
				reqs = append(reqs, goal.DoNotDo...)
			}
		}
	}
	for _, line := range confirmed {
		if text := strings.TrimSpace(line); text != "" {
			reqs = append(reqs, text)
		}
	}
	return reqs, nil
}

// boundedConformanceJSON shows fewer listed findings and undecided rules
// until the report fits the tool answer. The status and every count stay
// whole; what is no longer listed is counted in MoreFindings and MoreUnknown.
func boundedConformanceJSON(report ArchitectureConformance) (json.RawMessage, error) {
	shown := func() (int, int, int, int) {
		return len(report.Findings), len(report.Unknown), len(report.Sync), len(report.UnownedSample)
	}
	f0, u0, s0, o0 := shown()
	for {
		f, u, sy, o := shown()
		report.Omitted = conformanceOmitted(f0-f, u0-u, s0-sy, o0-o)
		raw, err := BoundedArchitectureJSON(report, "the summary alone is too large")
		if !errors.Is(err, projectcontext.ErrBudget) || f+u+sy+o == 0 {
			return raw, err
		}
		// Summary first: the status and every count stay; the lists are
		// cut, the least telling first, and the answer says how many.
		switch {
		case len(report.Unknown) > 0:
			keep := len(report.Unknown) / 2
			report.MoreUnknown += len(report.Unknown) - keep
			report.Unknown = report.Unknown[:keep]
		case len(report.UnownedSample) > 0:
			report.UnownedSample = report.UnownedSample[:len(report.UnownedSample)/2]
		case len(report.Sync) > 0:
			report.Sync = report.Sync[:len(report.Sync)/2]
		default:
			keep := len(report.Findings) / 2
			report.MoreFindings += len(report.Findings) - keep
			report.Findings = report.Findings[:keep]
		}
	}
}

// conformanceOmitted is the omitted line of a cut answer, "" when nothing
// was cut.
func conformanceOmitted(findings, unknown, sync, unowned int) string {
	var parts []string
	add := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(findings, "finding", "findings")
	add(unknown, "unchecked file", "unchecked files")
	add(sync, "out-of-date statement", "out-of-date statements")
	add(unowned, "unowned file name", "unowned file names")
	if len(parts) == 0 {
		return ""
	}
	return "Left out to fit the answer: " + strings.Join(parts, ", ") + ". The status and counts are complete; fix the findings shown and check again to see the rest."
}
