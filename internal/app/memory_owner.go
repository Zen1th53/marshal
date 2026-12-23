package app

// Owner memory: the local owner lists, reads, confirms, edits, rejects and
// tombstones project memory. Identity always comes from OpenLocalControl;
// every mutation goes through memoryCommand (scoped capability plus an
// idempotency receipt written in the same transaction as the change).
//
// Confirming a record makes it owner authority, which puts it in the project
// contract inventory. It never enters the required packet directly: the
// Marshal classifies it in a submitted contract and the owner accepts that.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/capability"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// Notice texts (exported so surfaces and tests use one wording).
const (
	MemoryNoticeContractStale = "The accepted project contract is now out of date: the Marshal must read marshal_project_contract_inventory again and submit the contract, and you accept it, before the next plan or task starts."
	MemoryNoticeRebindFormat  = "%s was required by the accepted project contract; the Marshal must submit the contract again naming %s, and you accept it, before the next plan or task starts."
	MemoryNoticeActiveRun     = "Work is running: it pauses at its next task until the contract is accepted again."
	// MemoryNoticeNotBindingFormat names a confirmed record whose category
	// does not bind workers; MemoryNoticeNotBindingBulkFormat counts them.
	MemoryNoticeNotBindingFormat     = "%s has the category %s: notes, done items and architecture records are not sent to workers in the brief as binding owner memory. To bind workers, choose decision, requirement or preference as its category."
	MemoryNoticeNotBindingBulkFormat = "%d of the confirmed records are notes, done items or architecture: they are not sent to workers in the brief as binding owner memory. To bind workers, choose decision, requirement or preference as their category."
)

// memoryNotBindingNotice tells the owner when the confirmed record will not
// reach workers as binding memory, so a confirmed note is never silently left
// out of their briefs.
func memoryNotBindingNotice(res *MemoryOwnerResult) {
	if res.Category == "" || workerMandatoryMemoryCategory(res.Category) {
		return
	}
	res.Notice = appendNotice(res.Notice, fmt.Sprintf(MemoryNoticeNotBindingFormat, res.ID, res.Category))
}

const (
	memoryNoticeIndexRepair = "The search index repairs at the next start."
	memoryReasonMaxBytes    = 2048
	memorySnippetBytes      = 240
	memoryOwnerListDefault  = 25
	memoryOwnerListMaximum  = 50
	memoryOwnerQueryMaximum = 256
)

// MemoryOwnerView selects which records an owner list shows.
type MemoryOwnerView string

const (
	MemoryOwnerViewActive    MemoryOwnerView = "active"
	MemoryOwnerViewCandidate MemoryOwnerView = "candidate"
	MemoryOwnerViewAwaiting  MemoryOwnerView = "awaiting"
	MemoryOwnerViewConfirmed MemoryOwnerView = "confirmed"
	MemoryOwnerViewAll       MemoryOwnerView = "all"
)

type MemoryOwnerQuery struct {
	View            MemoryOwnerView
	Category        model.MemoryCategory // "" = all
	Query           string               // case-insensitive substring of title+body, <=256 B
	IncludeSessions bool                 // default false: hides scope=session and IsSessionHistory
	After           string               // opaque cursor from MemoryOwnerPage.Next
	Limit           int                  // 1..50, default 25
}

type MemoryOwnerEntry struct {
	ID             string               `json:"id"`
	Title          string               `json:"title"`
	Category       model.MemoryCategory `json:"category"`
	Kind           model.MemoryKind     `json:"kind"`
	Lifecycle      string               `json:"lifecycle"`
	Authority      string               `json:"authority"`
	Scope          string               `json:"scope"`
	Revision       int64                `json:"revision"`
	ContentDigest  string               `json:"contentDigest"`
	BodyBytes      int                  `json:"bodyBytes"`
	Snippet        string               `json:"snippet"` // first 240 bytes of body, UTF-8 safe, one line
	SourceKind     string               `json:"sourceKind"`
	Provider       string               `json:"provider,omitempty"` // whose session noticed it, when known
	UpdatedAt      time.Time            `json:"updatedAt"`
	Mandatory      bool                 `json:"mandatory"` // listed in the accepted contract's required
	MandatoryClass string               `json:"mandatoryClass,omitempty"`
	Actions        []string             `json:"actions"` // subset of "confirm","edit","reject","tombstone"
	// Corrects is the confirmed record this one replaces when the owner
	// confirms it: a correction waiting for the owner.
	Corrects string `json:"corrects,omitempty"`
}

type MemoryOwnerPage struct {
	Entries []MemoryOwnerEntry `json:"entries"`
	Next    string             `json:"next,omitempty"`
	Counts  MemoryStatusReport `json:"counts"`
}

type MemoryOwnerRecord struct {
	MemoryOwnerEntry
	Body            string     `json:"body"`
	SourceReference string     `json:"sourceReference,omitempty"`
	Provider        string     `json:"provider,omitempty"` // ext_meta provider
	SessionID       string     `json:"sessionId,omitempty"`
	RunID           string     `json:"runId,omitempty"`
	HeadCommit      string     `json:"headCommit,omitempty"`
	BranchName      string     `json:"branchName,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	ObservedAt      time.Time  `json:"observedAt"`
	LastVerifiedAt  *time.Time `json:"lastVerifiedAt,omitempty"`
	ConfirmedBy     string     `json:"confirmedBy,omitempty"`
	EvidenceCount   int        `json:"evidenceCount"`
	Supersedes      []string   `json:"supersedes,omitempty"`
	SupersededBy    []string   `json:"supersededBy,omitempty"`
	TombstoneReason string     `json:"tombstoneReason,omitempty"`
}

type MemoryConfirmRequest struct {
	MemoryID         string
	ExpectedRevision int64
	ExpectedDigest   string
	Category         model.MemoryCategory // "" keeps the current category
	Rationale        string               // <=2048 B, optional
}

type MemoryEditRequest struct {
	MemoryID         string
	ExpectedRevision int64
	ExpectedDigest   string
	Title, Body      string               // required; limits from model.MemoryTitleMaxBytes/MemoryBodyMaxBytes
	Category         model.MemoryCategory // "" keeps
	Rationale        string
}

// MemoryDecisionRequest is a reject or a tombstone.
type MemoryDecisionRequest struct {
	MemoryID         string
	ExpectedRevision int64
	ExpectedDigest   string
	Reason           string // <=2048 B; required for tombstone
}

type MemoryOwnerResult struct {
	ID             string               `json:"id"` // the resulting record (new ID after edit)
	PreviousID     string               `json:"previousId,omitempty"`
	Revision       int64                `json:"revision"`
	ContentDigest  string               `json:"contentDigest"`
	Lifecycle      string               `json:"lifecycle"`
	Authority      string               `json:"authority"`
	Category       model.MemoryCategory `json:"category"`
	AlreadyDone    bool                 `json:"alreadyDone,omitempty"` // confirm on operator/policy: no write
	ContractStale  bool                 `json:"contractStale"`         // the accepted contract must be resubmitted
	RebindRequired bool                 `json:"rebindRequired"`        // the record was in accepted required
	Notice         string               `json:"notice,omitempty"`      // owner-facing sentence
}

// MemoryLegacyItem is one record of the bulk legacy review.
type MemoryLegacyItem struct{ MemoryOwnerEntry }

// requiredMemoryOwner mirrors requiredArchitectureOwner for both editions:
// only the local owner context of this runtime may read owner memory.
func requiredMemoryOwner(ctx context.Context, r *Runtime) (authz.Principal, error) {
	if r == nil || r.store == nil {
		return authz.Principal{}, fmt.Errorf("%w: memory store is unavailable", model.ErrUnavailable)
	}
	owner, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != r || owner.ProjectID() != r.ProjectIdentity() {
		return authz.Principal{}, authz.ErrDenied
	}
	principal := authz.Principal{ID: owner.ID(), Role: authz.Role{Name: "orchestrator", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
	query := capability.Query{Subject: capability.SubjectID(owner.ID()), TaskID: capability.TaskID(r.ProjectIdentity()), Kind: capability.KindFilesystemWrite, Resource: r.layout.Database, Action: "memory.owner-read"}
	if _, err := authz.CanWithCapability(ctx, principal, authz.AuthorityPolicyAdmin, r.layout.Database, query, capability.NewEngine(r.store, nil)); err != nil {
		return authz.Principal{}, err
	}
	return principal, nil
}

// OwnerMemoryList is the owner's paged memory list, newest updated first.
func (r *Runtime) OwnerMemoryList(ctx context.Context, q MemoryOwnerQuery) (MemoryOwnerPage, error) {
	principal, err := requiredMemoryOwner(ctx, r)
	if err != nil {
		return MemoryOwnerPage{}, err
	}
	filter, err := ownerMemoryFilter(q, r.ProjectID(), principal.ID)
	if err != nil {
		return MemoryOwnerPage{}, err
	}
	limit := filter.Limit
	filter.Limit = limit + 1
	records, err := r.store.ListOwnerMemory(ctx, filter)
	if err != nil {
		return MemoryOwnerPage{}, err
	}
	mandatory, err := r.mandatoryMemoryRefs(ctx)
	if err != nil {
		return MemoryOwnerPage{}, err
	}
	page := MemoryOwnerPage{Entries: make([]MemoryOwnerEntry, 0, min(len(records), limit))}
	for i, rec := range records {
		if i == limit {
			last := records[limit-1]
			page.Next = encodeMemoryOwnerCursor(last.UpdatedAt, last.ID)
			break
		}
		page.Entries = append(page.Entries, ownerMemoryEntry(rec, mandatory, principal.ID))
	}
	if page.Counts, err = r.MemoryStatusReport(ctx, r.ProjectID()); err != nil {
		return MemoryOwnerPage{}, err
	}
	return page, nil
}

func ownerMemoryFilter(q MemoryOwnerQuery, project, actor string) (store.OwnerMemoryFilter, error) {
	f := store.OwnerMemoryFilter{ProjectID: project, Actor: actor, Category: q.Category, Query: strings.TrimSpace(q.Query), IncludeSessions: q.IncludeSessions, Limit: q.Limit}
	if f.Limit == 0 {
		f.Limit = memoryOwnerListDefault
	}
	if f.Limit < 1 || f.Limit > memoryOwnerListMaximum {
		return f, fmt.Errorf("%w: limit must be 1..%d", model.ErrInvalid, memoryOwnerListMaximum)
	}
	if len(q.Query) > memoryOwnerQueryMaximum || !utf8.ValidString(q.Query) || strings.ContainsRune(q.Query, 0) {
		return f, fmt.Errorf("%w: search text must be valid UTF-8 of at most %d bytes", model.ErrInvalid, memoryOwnerQueryMaximum)
	}
	if q.Category != "" {
		if _, ok := model.ParseMemoryCategory(string(q.Category)); !ok {
			return f, fmt.Errorf("%w: category must be one of %s", model.ErrInvalid, memoryCategoryNames())
		}
	}
	switch q.View {
	case "", MemoryOwnerViewActive:
		f.Lifecycles = []model.MemoryLifecycle{model.MemoryCandidate, model.MemoryDurable, model.MemoryVerified}
	case MemoryOwnerViewCandidate:
		f.Lifecycles = []model.MemoryLifecycle{model.MemoryCandidate}
	case MemoryOwnerViewAwaiting:
		// Matches model.MemoryAwaitingConfirmation: agent project memory,
		// never session history, task memory or private memory.
		f.Lifecycles = []model.MemoryLifecycle{model.MemoryDurable, model.MemoryVerified}
		f.Authorities = []model.MemoryAuthority{model.AuthorityAgent}
		f.IncludeSessions = false
		f.Awaiting = true
	case MemoryOwnerViewConfirmed:
		f.Lifecycles = []model.MemoryLifecycle{model.MemoryDurable, model.MemoryVerified}
		f.Authorities = []model.MemoryAuthority{model.AuthorityOperator, model.AuthorityPolicy}
	case MemoryOwnerViewAll:
	default:
		return f, fmt.Errorf("%w: view must be active, candidate, awaiting, confirmed or all", model.ErrInvalid)
	}
	if q.After != "" {
		at, id, ok := decodeMemoryOwnerCursor(q.After)
		if !ok {
			return f, fmt.Errorf("%w: invalid list cursor", model.ErrInvalid)
		}
		f.AfterUpdated, f.AfterID = at, id
	}
	return f, nil
}

func encodeMemoryOwnerCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeMemoryOwnerCursor(cursor string) (time.Time, string, bool) {
	if len(cursor) > 512 {
		return time.Time{}, "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", false
	}
	ts, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" || len(id) > 256 || strings.ContainsRune(id, 0) {
		return time.Time{}, "", false
	}
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil || at.IsZero() {
		return time.Time{}, "", false
	}
	return at, id, true
}

// OwnerMemoryRecord returns one owner-visible record with its provenance.
func (r *Runtime) OwnerMemoryRecord(ctx context.Context, id string) (MemoryOwnerRecord, error) {
	return r.ownerMemoryRecord(ctx, id, false)
}

// OwnerMemoryRecordToRetire is OwnerMemoryRecord for a tombstone: it also
// finds task memory whose task row is gone.
func (r *Runtime) OwnerMemoryRecordToRetire(ctx context.Context, id string) (MemoryOwnerRecord, error) {
	return r.ownerMemoryRecord(ctx, id, true)
}

func (r *Runtime) ownerMemoryRecord(ctx context.Context, id string, retire bool) (MemoryOwnerRecord, error) {
	principal, err := requiredMemoryOwner(ctx, r)
	if err != nil {
		return MemoryOwnerRecord{}, err
	}
	read := r.store.ReadOwnerMemory
	if retire {
		read = r.store.ReadOwnerMemoryToRetire
	}
	rec, err := read(ctx, r.ProjectID(), principal.ID, strings.TrimSpace(id))
	if err != nil {
		return MemoryOwnerRecord{}, err
	}
	mandatory, err := r.mandatoryMemoryRefs(ctx)
	if err != nil {
		return MemoryOwnerRecord{}, err
	}
	out := MemoryOwnerRecord{
		MemoryOwnerEntry: ownerMemoryEntry(rec, mandatory, principal.ID),
		Body:             rec.Body, SourceReference: rec.Source.Reference,
		Provider: metaString(rec.ExtMeta, "provider"), SessionID: rec.SessionID, RunID: rec.RunID,
		HeadCommit: rec.HeadCommit, BranchName: rec.BranchName,
		CreatedAt: rec.CreatedAt, ObservedAt: rec.ObservedAt, LastVerifiedAt: rec.LastVerifiedAt,
		ConfirmedBy:   metaString(rec.ExtMeta, "confirmed_by"),
		EvidenceCount: len(rec.EvidenceIDs), Supersedes: rec.SupersedesID, SupersededBy: rec.SupersededBy,
		TombstoneReason: metaString(rec.ExtMeta, "tombstone_reason"),
	}
	return out, nil
}

// OwnerMemoryLegacy lists durable/verified agent, non-session records: the
// Marshal's notes that wait for the owner's confirmation. limit is 1..500.
func (r *Runtime) OwnerMemoryLegacy(ctx context.Context, category model.MemoryCategory, limit int) ([]MemoryOwnerEntry, MemoryStatusReport, error) {
	principal, err := requiredMemoryOwner(ctx, r)
	if err != nil {
		return nil, MemoryStatusReport{}, err
	}
	if limit == 0 {
		limit = 500
	}
	if limit < 1 || limit > 500 {
		return nil, MemoryStatusReport{}, fmt.Errorf("%w: limit must be 1..500", model.ErrInvalid)
	}
	if category != "" {
		if _, ok := model.ParseMemoryCategory(string(category)); !ok {
			return nil, MemoryStatusReport{}, fmt.Errorf("%w: category must be one of %s", model.ErrInvalid, memoryCategoryNames())
		}
	}
	records, err := r.store.ListOwnerMemory(ctx, store.OwnerMemoryFilter{ProjectID: r.ProjectID(), Actor: principal.ID, Category: category, Lifecycles: []model.MemoryLifecycle{model.MemoryDurable, model.MemoryVerified}, Authorities: []model.MemoryAuthority{model.AuthorityAgent}, Awaiting: true, Limit: limit})
	if err != nil {
		return nil, MemoryStatusReport{}, err
	}
	mandatory, err := r.mandatoryMemoryRefs(ctx)
	if err != nil {
		return nil, MemoryStatusReport{}, err
	}
	out := make([]MemoryOwnerEntry, 0, len(records))
	for _, rec := range records {
		if model.MemoryAwaitingConfirmation(rec) {
			out = append(out, ownerMemoryEntry(rec, mandatory, principal.ID))
		}
	}
	report, err := r.MemoryStatusReport(ctx, r.ProjectID())
	return out, report, err
}

func ownerMemoryEntry(rec model.MemoryRecordV2, mandatory map[string]string, actor string) MemoryOwnerEntry {
	class, required := mandatory[rec.ID]
	return MemoryOwnerEntry{
		ID: rec.ID, Title: rec.Title, Category: model.MemoryCategoryOf(rec), Kind: rec.Kind,
		Lifecycle: string(rec.Lifecycle), Authority: string(rec.Authority), Scope: rec.Scope,
		Revision: rec.Revision, ContentDigest: rec.ContentDigest, BodyBytes: len(rec.Body),
		Snippet: memorySnippet(rec.Body, memorySnippetBytes), SourceKind: rec.Source.Kind, UpdatedAt: rec.UpdatedAt,
		Provider:  metaString(rec.ExtMeta, "provider"),
		Mandatory: required, MandatoryClass: class, Actions: ownerMemoryActions(rec, actor),
		Corrects: waitingCorrection(rec),
	}
}

// waitingCorrection is the record rec corrects while rec waits for the
// owner's confirmation.
func waitingCorrection(rec model.MemoryRecordV2) string {
	if model.MemoryOwnerConfirmed(rec) {
		return ""
	}
	id, _ := rec.ExtMeta[memoryCorrectsKey].(string)
	return id
}

// ownerMemoryActions offers only what the commands accept for actor: confirm
// and edit pass checkOwnerMemoryScope, tombstone checkOwnerMemoryOwnership.
func ownerMemoryActions(rec model.MemoryRecordV2, actor string) []string {
	actions := []string{}
	session := rec.IsSessionHistory() || rec.Scope == string(model.ScopeSession)
	scoped := checkOwnerMemoryScope(rec, actor) == nil
	owned := checkOwnerMemoryOwnership(rec, actor) == nil
	switch rec.Lifecycle {
	case model.MemoryCandidate:
		if !session && scoped {
			actions = append(actions, "confirm")
		}
		if scoped {
			actions = append(actions, "edit")
		}
		actions = append(actions, "reject")
	case model.MemoryDurable, model.MemoryVerified:
		if rec.Authority == model.AuthorityAgent && !session && scoped {
			actions = append(actions, "confirm")
		}
		if scoped {
			actions = append(actions, "edit")
		}
		if owned {
			actions = append(actions, "tombstone")
		}
	}
	return actions
}

// memorySnippet is the first max bytes of body on one line, cut on a rune.
func memorySnippet(body string, max int) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(body) {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if !space {
				space = true
			}
			continue
		}
		add := utf8.RuneLen(r)
		if space {
			add++
		}
		if b.Len()+add > max {
			break
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

func memoryCategoryNames() string {
	names := make([]string, 0, 6)
	for _, c := range model.MemoryCategories() {
		names = append(names, string(c))
	}
	return strings.Join(names, ", ")
}

func validMemoryOwnerText(s string, limit int, multiline bool) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t'))
	})
}

func validMemoryReason(s string) bool {
	return s == "" || validMemoryOwnerText(s, memoryReasonMaxBytes, true)
}

// admitOwnerMemoryReason applies the edition's secret policy to an owner's
// rationale or reason as typed, before it is stored in ExtMeta. Scanned only
// inside the JSON-encoded metadata, a newline becomes the two characters
// backslash-n and "password<newline>= value" would slip past the assignment
// patterns. The default edition redacts; the governed edition refuses.
func admitOwnerMemoryReason(field, text string) (string, error) {
	if text == "" {
		return "", nil
	}
	out, _, err := security.NewFirewall(security.FirewallConfig{}).AdmitText(text)
	if err != nil {
		return "", fmt.Errorf("%w: the %s looks like it holds a secret; remove it and try again", model.ErrInvalid, field)
	}
	return out, nil
}

// checkOwnerMemoryEnvelope binds the envelope to the request exactly.
func checkOwnerMemoryEnvelope(e CommandEnvelope, id string, revision int64, digest string) error {
	if strings.TrimSpace(id) == "" || len(id) > 256 || id != e.TargetID || revision != e.ExpectedVersion || revision < 0 {
		return fmt.Errorf("%w: the command must name the memory and the revision it read", model.ErrInvalid)
	}
	if len(digest) != 64 {
		return fmt.Errorf("%w: the command must carry the content digest it read", model.ErrInvalid)
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return fmt.Errorf("%w: the command must carry the content digest it read", model.ErrInvalid)
	}
	return nil
}

func checkOwnerMemoryCAS(rec model.MemoryRecordV2, revision int64, digest string) error {
	if rec.Revision != revision || rec.ContentDigest != digest {
		return fmt.Errorf("%w: %s changed since it was read (revision %d, read %d)", model.ErrConflict, rec.ID, rec.Revision, revision)
	}
	return nil
}

// checkOwnerMemoryScope refuses records the owner cannot turn into project
// memory: task memory, private memory (another principal's or the owner's
// own), ACL-restricted memory and memory of another project, the same set
// memoryAwaitingSQL leaves out. Session history passes here: edit rewrites it
// as project memory, and confirm refuses it on its own.
func checkOwnerMemoryScope(rec model.MemoryRecordV2, actor string) error {
	switch model.MemoryScopeKind(rec.Scope) {
	case model.ScopeTask:
		return fmt.Errorf("%w: %s is task memory; save the decision as its own memory", model.ErrInvalid, rec.ID)
	case model.ScopeProject:
		if rec.ScopeID != rec.ProjectID {
			return fmt.Errorf("%w: %s belongs to another project", model.ErrInvalid, rec.ID)
		}
	case model.ScopeSession:
	default:
		if err := checkOwnerMemoryOwnership(rec, actor); err != nil {
			return err
		}
		return fmt.Errorf("%w: %s is %s memory, not project memory; save the decision as its own project memory", model.ErrInvalid, rec.ID, rec.Scope)
	}
	if rec.ACLScope != "" {
		return fmt.Errorf("%w: %s is restricted to one reader; save the decision as its own project memory", model.ErrInvalid, rec.ID)
	}
	return nil
}

// checkOwnerMemoryOwnership refuses another principal's private memory. A
// tombstone needs only this: the owner may retire task memory too.
func checkOwnerMemoryOwnership(rec model.MemoryRecordV2, actor string) error {
	switch model.MemoryScopeKind(rec.Scope) {
	case model.ScopeAgent, model.ScopeOperatorPrivate:
		if rec.ScopeID != actor {
			return fmt.Errorf("%w: %s is another principal's private memory", model.ErrInvalid, rec.ID)
		}
	}
	return nil
}

// checkOwnerMemoryBudget refuses a write that would make the confirmed set
// exceed what one plan can carry. addRecords is 0 or 1; deltaBytes may be
// negative for an edit that shortens a confirmed record.
func (r *Runtime) checkOwnerMemoryBudget(ctx context.Context, id string, addRecords, deltaBytes int) error {
	counts, err := r.store.MemoryStatusCounts(ctx, r.ProjectID())
	if err != nil {
		return err
	}
	records, bytes := counts.Confirmed+addRecords, counts.ConfirmedBytes+deltaBytes
	if records > projectcontext.MaximumRequiredMemoryRefs {
		return model.NewLimitError(fmt.Errorf("%w: owner-confirmed memory would hold %d records; one plan carries at most %d", model.ErrInvalid, records, projectcontext.MaximumRequiredMemoryRefs), model.Limit{Kind: "required_context", Subject: id, ActualBytes: int64(records), CapBytes: projectcontext.MaximumRequiredMemoryRefs, Action: "tombstone or merge old confirmed memories, then confirm again"})
	}
	if bytes > projectcontext.MaximumPacketBytes {
		return model.NewLimitError(fmt.Errorf("%w: owner-confirmed memory would hold %d bytes; one plan carries at most %d", model.ErrInvalid, bytes, projectcontext.MaximumPacketBytes), model.Limit{Kind: "required_context", Subject: id, ActualBytes: int64(bytes), CapBytes: projectcontext.MaximumPacketBytes, Action: "tombstone or merge old confirmed memories, or shorten this one, then try again"})
	}
	return nil
}

func memoryRecordBytes(rec model.MemoryRecordV2) int { return len(rec.Title) + len(rec.Body) }

// ownerMemoryNotice reports contract churn after a change of eligible memory.
func (r *Runtime) ownerMemoryNotice(ctx context.Context, res *MemoryOwnerResult, previousID string, mandatory map[string]string) {
	if previousID != "" {
		_, res.RebindRequired = mandatory[previousID]
	}
	res.ContractStale = res.RebindRequired || r.contractInventoryAffected(ctx)
	if !res.ContractStale {
		return
	}
	notice := MemoryNoticeContractStale
	if res.RebindRequired {
		if res.Lifecycle == string(model.MemoryTombstoned) {
			notice = previousID + " was required by the accepted project contract and is no longer active. " + MemoryNoticeContractStale
		} else {
			// An edit names its replacement; a relabelled record names itself
			// at its new revision.
			notice = fmt.Sprintf(MemoryNoticeRebindFormat, previousID, res.ID)
		}
	}
	if active, err := r.store.HasActiveGoalOrRun(ctx, r.ProjectID()); err == nil && active {
		notice += " " + MemoryNoticeActiveRun
	}
	res.Notice = notice
}

func appendNotice(notice, more string) string {
	if notice == "" {
		return more
	}
	return notice + " " + more
}

func ownerMemoryResult(rec model.MemoryRecordV2) MemoryOwnerResult {
	return MemoryOwnerResult{ID: rec.ID, Revision: rec.Revision, ContentDigest: rec.ContentDigest, Lifecycle: string(rec.Lifecycle), Authority: string(rec.Authority), Category: model.MemoryCategoryOf(rec)}
}

// noteOwnerMemoryEvent appends the owner decision to the audit event log. The
// command receipt and command audit row already committed with the change.
func (r *Runtime) noteOwnerMemoryEvent(ctx context.Context, eventType, actor string, data map[string]any) {
	id, err := model.NewID("EVENT-MEMORY-")
	if err != nil {
		return
	}
	data["actor"] = actor
	_ = r.store.AppendEvent(context.WithoutCancel(ctx), nil, model.Event{ID: id, Type: eventType, ProjectID: r.ProjectID(), Timestamp: time.Now().UTC(), Data: data})
}

// ownerMemoryReplay returns the stored outcome of a command that already
// committed under this idempotency key.
func (r *Runtime) ownerMemoryReplay(ctx context.Context, command store.CommandRecord, actor, resultID, previousID string) (MemoryOwnerResult, bool, error) {
	version, found, err := r.store.MemoryCommandResult(ctx, command)
	if err != nil || !found {
		return MemoryOwnerResult{}, false, err
	}
	read := r.store.ReadOwnerMemory
	if command.Operation == "memory.tombstone" {
		read = r.store.ReadOwnerMemoryToRetire
	}
	rec, err := read(ctx, r.ProjectID(), actor, resultID)
	if err != nil {
		return MemoryOwnerResult{}, true, err
	}
	res := ownerMemoryResult(rec)
	if previousID != "" {
		res.PreviousID = previousID
	} else if rec.Revision != version {
		res.Revision = version
	}
	return res, true, nil
}

// OwnerMemoryRequestCommitted reports whether the owner memory command sent
// with this idempotency key committed, directly or under the derived key a
// confirm or reject uses after a pending approval. The Board uses it to
// finish a Web receipt the command outlived; it never replays the command.
func (r *Runtime) OwnerMemoryRequestCommitted(ctx context.Context, idempotencyKey string) (bool, error) {
	if r == nil || r.store == nil || strings.TrimSpace(idempotencyKey) == "" {
		return false, model.ErrInvalid
	}
	for _, k := range []string{idempotencyKey, idempotencyKey + ":confirm", idempotencyKey + ":reject"} {
		sum := sha256.Sum256([]byte(k))
		found, err := r.store.CommandKeyCommitted(ctx, r.ProjectIdentity(), hex.EncodeToString(sum[:]))
		if err != nil || found {
			return found, err
		}
	}
	return false, nil
}

func (r *Runtime) pendingContinuationCandidate(id string) bool {
	r.permissionMu.Lock()
	defer r.permissionMu.Unlock()
	_, ok := r.continuationCandidates[id]
	return ok
}

// CommandConfirmMemory makes a Marshal-saved (agent) memory owner memory.
func (r *Runtime) CommandConfirmMemory(ctx context.Context, e CommandEnvelope, req MemoryConfirmRequest) (MemoryOwnerResult, error) {
	req.MemoryID, req.Rationale = strings.TrimSpace(req.MemoryID), strings.TrimSpace(req.Rationale)
	if err := checkOwnerMemoryEnvelope(e, req.MemoryID, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if !validMemoryReason(req.Rationale) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: rationale must be text of at most %d bytes", model.ErrInvalid, memoryReasonMaxBytes)
	}
	if req.Category != "" {
		if _, ok := model.ParseMemoryCategory(string(req.Category)); !ok {
			return MemoryOwnerResult{}, fmt.Errorf("%w: category must be one of %s", model.ErrInvalid, memoryCategoryNames())
		}
	}
	// Screened before anything is applied, the pending approval included.
	var err error
	if req.Rationale, err = admitOwnerMemoryReason("rationale", req.Rationale); err != nil {
		return MemoryOwnerResult{}, err
	}
	cctx, p, command, err := r.memoryCommand(ctx, e, "memory.confirm", req)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if res, done, err := r.ownerMemoryReplay(ctx, command, p.ID, req.MemoryID, ""); done {
		return res, err
	}
	// A confirm that first approved a pending candidate committed under the
	// derived key at the approved revision.
	inner := CommandEnvelope{ProjectID: e.ProjectID, SessionID: e.SessionID, TargetID: e.TargetID, ExpectedVersion: req.ExpectedRevision + 1, IdempotencyKey: e.IdempotencyKey + ":confirm"}
	if _, _, innerCommand, innerErr := r.memoryCommand(ctx, inner, "memory.confirm", req); innerErr == nil {
		if res, done, err := r.ownerMemoryReplay(ctx, innerCommand, p.ID, req.MemoryID, ""); done {
			return res, err
		}
	}
	rec, err := r.store.ReadOwnerMemory(ctx, r.ProjectID(), p.ID, req.MemoryID)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if err = checkOwnerMemoryCAS(rec, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if rec.IsSessionHistory() || rec.Scope == string(model.ScopeSession) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: %s is session history; save the decision as its own memory and confirm that", model.ErrInvalid, rec.ID)
	}
	if err = checkOwnerMemoryScope(rec, p.ID); err != nil {
		return MemoryOwnerResult{}, err
	}
	if rec.Lifecycle != model.MemoryCandidate && rec.Lifecycle != model.MemoryDurable && rec.Lifecycle != model.MemoryVerified {
		return MemoryOwnerResult{}, fmt.Errorf("%w: %s is %s; only a candidate or a saved memory can be confirmed", model.ErrInvalid, rec.ID, rec.Lifecycle)
	}
	mandatory, err := r.mandatoryMemoryRefs(ctx)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if model.MemoryOwnerConfirmed(rec) {
		if req.Category == "" || req.Category == model.MemoryCategoryOf(rec) {
			res := ownerMemoryResult(rec)
			res.AlreadyDone = true
			memoryNotBindingNotice(&res)
			return res, nil
		}
		// Owner memory already: only its category label changes.
		updated, err := r.store.UpdateMemory(cctx, r.ProjectID(), rec.ID, rec.Revision, func(m *model.MemoryRecordV2) error {
			if m.ContentDigest != req.ExpectedDigest {
				return model.ErrConflict
			}
			if m.ExtMeta == nil {
				m.ExtMeta = map[string]any{}
			}
			m.ExtMeta[model.MemoryExtMetaCategory] = string(req.Category)
			return nil
		})
		if err != nil {
			return MemoryOwnerResult{}, err
		}
		res := ownerMemoryResult(updated)
		// The new revision no longer matches an accepted contract's binding.
		r.ownerMemoryNotice(ctx, &res, rec.ID, mandatory)
		if err := r.memoryService.IndexRecord(ctx, updated); err != nil {
			res.Notice = appendNotice(res.Notice, memoryNoticeIndexRepair)
		}
		memoryNotBindingNotice(&res)
		r.noteOwnerMemoryEvent(ctx, "memory.owner_confirmed", p.ID, map[string]any{"memory_id": updated.ID, "revision": updated.Revision, "category": string(req.Category), "category_only": true, "rebind_required": res.RebindRequired})
		return res, nil
	}
	if err = r.checkOwnerMemoryBudget(ctx, rec.ID, 1, memoryRecordBytes(rec)); err != nil {
		return MemoryOwnerResult{}, err
	}
	// approved is set once the pending approval committed: a later failure
	// then names the new revision so the surface reads it again.
	approved := false
	approvedFirst := func(err error, rec model.MemoryRecordV2) error {
		return fmt.Errorf("%w; %s was approved first and is now revision %d: read it again and confirm that revision", err, rec.ID, rec.Revision)
	}
	if rec.Lifecycle == model.MemoryCandidate && r.pendingContinuationCandidate(rec.ID) {
		// Apply the existing approval first, outside this command's receipt,
		// so the live review queue and its audit settle the same way.
		if err = r.CommandPermission(ctx, r.ownerMemoryApprovalRequest(ctx, rec), true, "owner confirmed memory"); err != nil {
			return MemoryOwnerResult{}, err
		}
		if rec, err = r.store.ReadOwnerMemory(ctx, r.ProjectID(), p.ID, req.MemoryID); err != nil {
			return MemoryOwnerResult{}, err
		}
		if rec.Lifecycle != model.MemoryDurable && rec.Lifecycle != model.MemoryVerified {
			return MemoryOwnerResult{}, fmt.Errorf("%w: %s was not approved", model.ErrConflict, rec.ID)
		}
		inner.ExpectedVersion = rec.Revision
		approved = true
		if cctx, _, _, err = r.memoryCommand(ctx, inner, "memory.confirm", req); err != nil {
			return MemoryOwnerResult{}, approvedFirst(err, rec)
		}
	}
	now := time.Now().UTC()
	digest := rec.ContentDigest
	// A correction the Marshal saved replaces the confirmed record it names
	// only now, with the owner's confirmation.
	corrects := r.memoryCorrectionOf(ctx, rec)
	updated, err := r.store.UpdateMemory(cctx, r.ProjectID(), rec.ID, rec.Revision, func(m *model.MemoryRecordV2) error {
		if m.ContentDigest != digest {
			return model.ErrConflict
		}
		if corrects != "" {
			m.SupersedesID = []string{corrects}
		}
		if m.Lifecycle != model.MemoryVerified {
			m.Lifecycle = model.MemoryDurable
		}
		m.Authority = model.AuthorityOperator
		if m.Scope == string(model.ScopeSession) {
			m.Scope, m.ScopeID = string(model.ScopeProject), r.ProjectID()
		}
		m.LastVerifiedAt = &now
		if m.ExtMeta == nil {
			m.ExtMeta = map[string]any{}
		}
		m.ExtMeta["confirmed_by"] = p.ID
		m.ExtMeta["confirmed_at"] = now.Format(time.RFC3339)
		if req.Rationale != "" {
			m.ExtMeta["confirm_rationale"] = req.Rationale
		}
		m.ExtMeta["promoted_by"] = p.ID
		if req.Category != "" {
			m.ExtMeta[model.MemoryExtMetaCategory] = string(req.Category)
		}
		return nil
	})
	if err != nil {
		if approved {
			return MemoryOwnerResult{}, approvedFirst(err, rec)
		}
		return MemoryOwnerResult{}, err
	}
	res := ownerMemoryResult(updated)
	if corrects != "" {
		if err := r.retireCorrectedMemory(ctx, corrects, updated.ID); err != nil {
			res.Notice = appendNotice(res.Notice, "The record it corrects, "+corrects+", could not be retired: retire it on the Memory view.")
		} else {
			res.PreviousID = corrects
			r.ownerMemoryNotice(ctx, &res, corrects, mandatory)
			if old, err := r.store.GetMemoryV2(ctx, r.ProjectID(), corrects); err == nil {
				_ = r.memoryService.IndexRecord(ctx, old)
			}
		}
	}
	// An agent record can be required as an additional fact; its new
	// revision no longer matches that binding.
	r.ownerMemoryNotice(ctx, &res, rec.ID, mandatory)
	if err := r.memoryService.IndexRecord(ctx, updated); err != nil {
		res.Notice = appendNotice(res.Notice, memoryNoticeIndexRepair)
	}
	memoryNotBindingNotice(&res)
	r.noteOwnerMemoryEvent(ctx, "memory.owner_confirmed", p.ID, map[string]any{"memory_id": updated.ID, "revision": updated.Revision, "category": string(res.Category), "contract_stale": res.ContractStale})
	return res, nil
}

// ownerEditMemoryID is deterministic per edited record and idempotency key,
// so a retried edit names the same replacement.
func ownerEditMemoryID(oldID, key string) string {
	sum := sha256.Sum256([]byte(oldID + "\x00edit\x00" + key))
	return "MEM-" + hex.EncodeToString(sum[:])[:32]
}

// CommandEditMemory replaces a memory with an owner-written record that
// supersedes it. The old record stays as history.
func (r *Runtime) CommandEditMemory(ctx context.Context, e CommandEnvelope, req MemoryEditRequest) (MemoryOwnerResult, error) {
	req.MemoryID, req.Title, req.Body, req.Rationale = strings.TrimSpace(req.MemoryID), strings.TrimSpace(req.Title), strings.TrimSpace(req.Body), strings.TrimSpace(req.Rationale)
	if err := checkOwnerMemoryEnvelope(e, req.MemoryID, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if !validMemoryOwnerText(req.Title, model.MemoryTitleMaxBytes, false) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: title is required: one line of at most %d bytes without control characters", model.ErrInvalid, model.MemoryTitleMaxBytes)
	}
	if !validMemoryOwnerText(req.Body, model.MemoryBodyMaxBytes, true) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: body is required: at most %d bytes, no control characters other than newline and tab", model.ErrInvalid, model.MemoryBodyMaxBytes)
	}
	if !validMemoryReason(req.Rationale) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: rationale must be text of at most %d bytes", model.ErrInvalid, memoryReasonMaxBytes)
	}
	if req.Category != "" {
		if _, ok := model.ParseMemoryCategory(string(req.Category)); !ok {
			return MemoryOwnerResult{}, fmt.Errorf("%w: category must be one of %s", model.ErrInvalid, memoryCategoryNames())
		}
	}
	var err error
	if req.Rationale, err = admitOwnerMemoryReason("rationale", req.Rationale); err != nil {
		return MemoryOwnerResult{}, err
	}
	cctx, p, command, err := r.memoryCommand(ctx, e, "memory.edit", req)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	newID := ownerEditMemoryID(req.MemoryID, e.IdempotencyKey)
	mandatory, err := r.mandatoryMemoryRefs(ctx)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if res, done, err := r.ownerMemoryReplay(ctx, command, p.ID, newID, req.MemoryID); done {
		if err == nil {
			r.ownerMemoryNotice(ctx, &res, req.MemoryID, mandatory)
		}
		return res, err
	}
	old, err := r.store.ReadOwnerMemory(ctx, r.ProjectID(), p.ID, req.MemoryID)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if err = checkOwnerMemoryCAS(old, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if err = checkOwnerMemoryScope(old, p.ID); err != nil {
		return MemoryOwnerResult{}, err
	}
	if old.Lifecycle != model.MemoryCandidate && old.Lifecycle != model.MemoryDurable && old.Lifecycle != model.MemoryVerified {
		return MemoryOwnerResult{}, fmt.Errorf("%w: %s is %s; only a candidate or a saved memory can be edited", model.ErrInvalid, old.ID, old.Lifecycle)
	}
	category := req.Category
	if category == "" {
		category = model.MemoryCategoryOf(old)
	}
	now := time.Now().UTC()
	scope, scopeID := old.Scope, old.ScopeID
	if scope == string(model.ScopeSession) {
		scope, scopeID = string(model.ScopeProject), r.ProjectID()
	}
	meta := map[string]any{}
	if provider, ok := old.ExtMeta["provider"]; ok {
		meta["provider"] = provider
	}
	meta[model.MemoryExtMetaCategory] = string(category)
	meta["edited_by"] = p.ID
	meta["edited_at"] = now.Format(time.RFC3339)
	if req.Rationale != "" {
		meta["edit_rationale"] = req.Rationale
	}
	meta["confirmed_by"] = p.ID
	revised := model.MemoryRecordV2{
		ID: newID, ProjectID: r.ProjectID(), Kind: category.Kind(), Lifecycle: model.MemoryDurable,
		Confidence: old.Confidence, Authority: model.AuthorityOperator, Title: req.Title, Body: req.Body,
		Scope: scope, ScopeID: scopeID, ACLScope: old.ACLScope,
		Source:      model.MemorySource{Kind: "operator_edit", Reference: old.ID},
		EvidenceIDs: append([]string(nil), old.EvidenceIDs...), SupersedesID: []string{old.ID},
		ObservedAt: now, IngestedAt: now, ValidFrom: now, LastVerifiedAt: &now, CreatedAt: now, UpdatedAt: now,
		ExtMeta: meta,
	}
	revised.ContentDigest = revised.CanonicalDigest()
	addRecords, delta := 1, memoryRecordBytes(revised)
	if model.MemoryOwnerConfirmed(old) {
		addRecords, delta = 0, memoryRecordBytes(revised)-memoryRecordBytes(old)
	}
	if err = r.checkOwnerMemoryBudget(ctx, revised.ID, addRecords, delta); err != nil {
		return MemoryOwnerResult{}, err
	}
	superseded, stored, err := r.store.ReviseMemory(cctx, r.ProjectID(), old.ID, req.ExpectedRevision, req.ExpectedDigest, revised)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	r.dropContinuationCandidate(old.ID)
	res := ownerMemoryResult(stored)
	res.PreviousID = old.ID
	r.ownerMemoryNotice(ctx, &res, old.ID, mandatory)
	indexErr := r.memoryService.IndexRecord(ctx, superseded)
	if err := r.memoryService.IndexRecord(ctx, stored); err != nil || indexErr != nil {
		res.Notice = appendNotice(res.Notice, memoryNoticeIndexRepair)
	}
	memoryNotBindingNotice(&res)
	r.noteOwnerMemoryEvent(ctx, "memory.owner_edited", p.ID, map[string]any{"memory_id": stored.ID, "previous_id": old.ID, "category": string(category), "rebind_required": res.RebindRequired})
	return res, nil
}

func (r *Runtime) dropContinuationCandidate(id string) {
	r.permissionMu.Lock()
	delete(r.continuationCandidates, id)
	r.permissionMu.Unlock()
}

// CommandRejectMemory rejects a candidate.
func (r *Runtime) CommandRejectMemory(ctx context.Context, e CommandEnvelope, req MemoryDecisionRequest) (MemoryOwnerResult, error) {
	req.MemoryID, req.Reason = strings.TrimSpace(req.MemoryID), strings.TrimSpace(req.Reason)
	if err := checkOwnerMemoryEnvelope(e, req.MemoryID, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if !validMemoryReason(req.Reason) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: reason must be text of at most %d bytes", model.ErrInvalid, memoryReasonMaxBytes)
	}
	var err error
	if req.Reason, err = admitOwnerMemoryReason("reason", req.Reason); err != nil {
		return MemoryOwnerResult{}, err
	}
	cctx, p, command, err := r.memoryCommand(ctx, e, "memory.reject", req)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if res, done, err := r.ownerMemoryReplay(ctx, command, p.ID, req.MemoryID, ""); done {
		return res, err
	}
	// A reject that first declined a pending candidate committed its reason
	// under the derived key at the declined revision.
	inner := CommandEnvelope{ProjectID: e.ProjectID, SessionID: e.SessionID, TargetID: e.TargetID, ExpectedVersion: req.ExpectedRevision + 1, IdempotencyKey: e.IdempotencyKey + ":reject"}
	if _, _, innerCommand, innerErr := r.memoryCommand(ctx, inner, "memory.reject", req); innerErr == nil {
		if res, done, err := r.ownerMemoryReplay(ctx, innerCommand, p.ID, req.MemoryID, ""); done {
			return res, err
		}
	}
	rec, err := r.store.ReadOwnerMemory(ctx, r.ProjectID(), p.ID, req.MemoryID)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if err = checkOwnerMemoryCAS(rec, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if rec.Lifecycle != model.MemoryCandidate {
		return MemoryOwnerResult{}, fmt.Errorf("%w: %s is %s; only a candidate can be rejected; tombstone a saved memory instead", model.ErrInvalid, rec.ID, rec.Lifecycle)
	}
	if r.pendingContinuationCandidate(rec.ID) {
		if err = r.CommandPermission(ctx, r.ownerMemoryApprovalRequest(ctx, rec), false, "owner rejected memory"); err != nil {
			return MemoryOwnerResult{}, err
		}
		current, err := r.store.ReadOwnerMemory(ctx, r.ProjectID(), p.ID, rec.ID)
		if err != nil {
			return MemoryOwnerResult{}, err
		}
		// The decline is applied; the owner's reason and the command receipt
		// follow under the derived key, so a retry replays this answer.
		inner.ExpectedVersion = current.Revision
		ictx, _, _, err := r.memoryCommand(ctx, inner, "memory.reject", req)
		if err == nil {
			current, err = r.store.UpdateMemory(ictx, r.ProjectID(), current.ID, current.Revision, func(m *model.MemoryRecordV2) error {
				if m.ExtMeta == nil {
					m.ExtMeta = map[string]any{}
				}
				m.ExtMeta["rejected_by"] = p.ID
				if req.Reason != "" {
					m.ExtMeta["rejected_reason"] = req.Reason
				}
				return nil
			})
		}
		if err != nil {
			return MemoryOwnerResult{}, fmt.Errorf("%w; %s was rejected, but its reason was not saved", err, rec.ID)
		}
		r.noteOwnerMemoryEvent(ctx, "memory.owner_rejected", p.ID, map[string]any{"memory_id": current.ID, "revision": current.Revision})
		return ownerMemoryResult(current), nil
	}
	digest := rec.ContentDigest
	updated, err := r.store.UpdateMemory(cctx, r.ProjectID(), rec.ID, rec.Revision, func(m *model.MemoryRecordV2) error {
		if m.ContentDigest != digest || m.Lifecycle != model.MemoryCandidate {
			return model.ErrConflict
		}
		m.Lifecycle = model.MemoryRejected
		if m.ExtMeta == nil {
			m.ExtMeta = map[string]any{}
		}
		m.ExtMeta["rejected_by"] = p.ID
		if req.Reason != "" {
			m.ExtMeta["rejected_reason"] = req.Reason
		}
		return nil
	})
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	res := ownerMemoryResult(updated)
	if err := r.memoryService.IndexRecord(ctx, updated); err != nil {
		res.Notice = memoryNoticeIndexRepair
	}
	r.noteOwnerMemoryEvent(ctx, "memory.owner_rejected", p.ID, map[string]any{"memory_id": updated.ID, "revision": updated.Revision})
	return res, nil
}

// CommandTombstoneMemory retires a saved (durable or verified) memory.
func (r *Runtime) CommandTombstoneMemory(ctx context.Context, e CommandEnvelope, req MemoryDecisionRequest) (MemoryOwnerResult, error) {
	req.MemoryID, req.Reason = strings.TrimSpace(req.MemoryID), strings.TrimSpace(req.Reason)
	if err := checkOwnerMemoryEnvelope(e, req.MemoryID, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if req.Reason == "" || !validMemoryReason(req.Reason) {
		return MemoryOwnerResult{}, fmt.Errorf("%w: a reason of at most %d bytes is required", model.ErrInvalid, memoryReasonMaxBytes)
	}
	var err error
	if req.Reason, err = admitOwnerMemoryReason("reason", req.Reason); err != nil {
		return MemoryOwnerResult{}, err
	}
	cctx, p, command, err := r.memoryCommand(ctx, e, "memory.tombstone", req)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	mandatory, err := r.mandatoryMemoryRefs(ctx)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if res, done, err := r.ownerMemoryReplay(ctx, command, p.ID, req.MemoryID, ""); done {
		return res, err
	}
	// A task record stays retirable after its task row is gone, as the CLI
	// tombstone always allowed.
	rec, err := r.store.ReadOwnerMemoryToRetire(ctx, r.ProjectID(), p.ID, req.MemoryID)
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	if err = checkOwnerMemoryCAS(rec, req.ExpectedRevision, req.ExpectedDigest); err != nil {
		return MemoryOwnerResult{}, err
	}
	if err = checkOwnerMemoryOwnership(rec, p.ID); err != nil {
		return MemoryOwnerResult{}, err
	}
	if rec.Lifecycle != model.MemoryDurable && rec.Lifecycle != model.MemoryVerified {
		return MemoryOwnerResult{}, fmt.Errorf("%w: %s is %s; only a saved memory can be tombstoned; reject a candidate instead", model.ErrInvalid, rec.ID, rec.Lifecycle)
	}
	wasConfirmed := model.MemoryOwnerConfirmed(rec)
	digest := rec.ContentDigest
	updated, err := r.store.UpdateMemory(cctx, r.ProjectID(), rec.ID, rec.Revision, func(m *model.MemoryRecordV2) error {
		if m.ContentDigest != digest {
			return model.ErrConflict
		}
		// Same mutation as store.TombstoneMemory.
		m.Lifecycle = model.MemoryTombstoned
		if m.ExtMeta == nil {
			m.ExtMeta = make(map[string]any)
		}
		m.ExtMeta["tombstone_reason"] = req.Reason
		return nil
	})
	if err != nil {
		return MemoryOwnerResult{}, err
	}
	res := ownerMemoryResult(updated)
	// An agent record can be required too (as an additional fact): its
	// retirement needs the same notice as a confirmed one.
	if _, required := mandatory[rec.ID]; wasConfirmed || required {
		r.ownerMemoryNotice(ctx, &res, rec.ID, mandatory)
	}
	if err := r.memoryService.IndexRecord(ctx, updated); err != nil {
		res.Notice = appendNotice(res.Notice, memoryNoticeIndexRepair)
	}
	r.noteOwnerMemoryEvent(ctx, "memory.owner_tombstoned", p.ID, map[string]any{"memory_id": updated.ID, "revision": updated.Revision, "rebind_required": res.RebindRequired})
	return res, nil
}

// ReadOwnerMemoryBodyFile reads a memory body the owner wrote to a file
// beneath the project root (relative path, no symlinks, regular file).
func (r *Runtime) ReadOwnerMemoryBodyFile(ctx context.Context, path string) (string, error) {
	if _, err := requiredMemoryOwner(ctx, r); err != nil {
		return "", err
	}
	data, _, err := r.readMemoryActionFile(path)
	if err != nil {
		return "", err
	}
	if len(data) > model.MemoryBodyMaxBytes || !utf8.Valid(data) {
		return "", fmt.Errorf("%w: the body file must be UTF-8 text of at most %d bytes", model.ErrInvalid, model.MemoryBodyMaxBytes)
	}
	return string(data), nil
}
