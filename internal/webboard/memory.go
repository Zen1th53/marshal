package webboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// The Memory tab reads the owner's project memory through MemorySource and
// changes it only through POST /api/act (memory/confirm, memory/edit,
// memory/reject, memory/tombstone) with the usual preview and confirm. The
// JSON names below are those of app.MemoryOwnerEntry, app.MemoryOwnerRecord
// and app.MemoryStatusReport; webboard keeps its own copies so it does not
// import app.

// MemoryViews are the list views the page may ask for.
var MemoryViews = []string{"active", "candidate", "awaiting", "confirmed", "all"}

const (
	memoryTitleMaxBytes = model.MemoryTitleMaxBytes
	memoryBodyMaxBytes  = model.MemoryBodyMaxBytes
	// memoryReasonMaxBytes bounds a reject or tombstone reason and an edit
	// or confirm rationale.
	memoryReasonMaxBytes = 2000
	memoryQueryMaxBytes  = 256
	memoryIDMaxBytes     = 256
	memoryListMax        = 50
	memoryListDefault    = 25
)

var memoryIDPattern = regexp.MustCompile(`^MEM-[A-Za-z0-9-]+$`)

// MemoryOps are the owner memory operations of the Memory tab.
var MemoryOps = []string{"memory/confirm", "memory/edit", "memory/reject", "memory/tombstone"}

// IsMemoryOp reports whether op is one of MemoryOps.
func IsMemoryOp(op string) bool {
	for _, o := range MemoryOps {
		if o == op {
			return true
		}
	}
	return false
}

// ValidMemoryID reports whether id is a memory record ID the page may name.
func ValidMemoryID(id string) bool {
	return len(id) <= memoryIDMaxBytes && memoryIDPattern.MatchString(id)
}

// ValidMemoryCategory reports whether c is empty or one of the six categories.
func ValidMemoryCategory(c string) bool {
	if c == "" {
		return true
	}
	_, ok := model.ParseMemoryCategory(c)
	return ok
}

func validMemoryView(v string) bool {
	for _, name := range MemoryViews {
		if v == name {
			return true
		}
	}
	return false
}

// MemoryQuery is one list request of the Memory tab.
type MemoryQuery struct {
	View     string
	Category string
	Query    string
	After    string
	Limit    int
}

// MemoryEntry is one row of the Memory tab (app.MemoryOwnerEntry).
type MemoryEntry struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Category       string    `json:"category"`
	Kind           string    `json:"kind"`
	Lifecycle      string    `json:"lifecycle"`
	Authority      string    `json:"authority"`
	Scope          string    `json:"scope"`
	Revision       int64     `json:"revision"`
	ContentDigest  string    `json:"contentDigest"`
	BodyBytes      int       `json:"bodyBytes"`
	Snippet        string    `json:"snippet"`
	SourceKind     string    `json:"sourceKind"`
	Provider       string    `json:"provider,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
	Mandatory      bool      `json:"mandatory"`
	MandatoryClass string    `json:"mandatoryClass,omitempty"`
	Actions        []string  `json:"actions"`
	Corrects       string    `json:"corrects,omitempty"`
}

// MemoryRecord is one record with its body and provenance
// (app.MemoryOwnerRecord).
type MemoryRecord struct {
	MemoryEntry
	Body            string     `json:"body"`
	SourceReference string     `json:"sourceReference,omitempty"`
	Provider        string     `json:"provider,omitempty"`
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

// MemoryMandatory is the owner-confirmed memory budget
// (app.MemoryMandatoryBudget).
type MemoryMandatory struct {
	Records   int `json:"records"`
	RecordCap int `json:"recordCap"`
	Bytes     int `json:"bytes"`
	ByteCap   int `json:"byteCap"`
	Percent   int `json:"percent"`
}

// MemoryCounts is the honest memory status (app.MemoryStatusReport).
type MemoryCounts struct {
	ProjectID            string          `json:"project_id"`
	Version              string          `json:"version"`
	SchemaVersion        int             `json:"schema_version"`
	Healthy              bool            `json:"healthy"`
	Problems             []string        `json:"problems,omitempty"`
	Warnings             []string        `json:"warnings,omitempty"`
	Total                int             `json:"total"`
	ByLifecycle          map[string]int  `json:"by_lifecycle"`
	ByAuthority          map[string]int  `json:"by_authority"`
	ByCategory           map[string]int  `json:"by_category"`
	SessionHistory       int             `json:"session_history"`
	Candidates           int             `json:"candidates"`
	AwaitingConfirmation int             `json:"awaiting_confirmation"`
	Confirmed            int             `json:"confirmed"`
	Mandatory            MemoryMandatory `json:"mandatory"`
}

// MemoryList is the body of GET /api/memory (app.MemoryOwnerPage).
type MemoryList struct {
	Entries []MemoryEntry `json:"entries"`
	Next    string        `json:"next,omitempty"`
	Counts  MemoryCounts  `json:"counts"`
}

// MemorySource reads the owner's memory. Both functions run with the local
// owner's authority; a nil function leaves its endpoint unavailable.
type MemorySource struct {
	List   func(context.Context, MemoryQuery) (MemoryList, error)
	Record func(context.Context, string) (MemoryRecord, error)
}

type memoryPointer = atomic.Pointer[MemorySource]

// ConfigureMemory enables GET /api/memory and GET /api/memory/record.
func (s *Server) ConfigureMemory(src MemorySource) { s.memory.Store(&src) }

// memoryText is record text for the page. Memory was firewalled when it
// was written; this is display defense only.
func memoryText(text string) string {
	return redaction.RedactAll(strings.ToValidUTF8(text, "?"))
}

func memoryEntryForPage(e MemoryEntry) MemoryEntry {
	e.Title = memoryText(e.Title)
	e.Snippet = memoryText(e.Snippet)
	e.Provider = memoryText(e.Provider)
	if e.Actions == nil {
		e.Actions = []string{}
	}
	return e
}

// parseMemoryQuery checks the list parameters; ok is false on any invalid one.
func parseMemoryQuery(q *http.Request) (MemoryQuery, bool) {
	v := q.URL.Query()
	for key, values := range v {
		switch key {
		case "view", "category", "q", "after", "limit":
		default:
			return MemoryQuery{}, false
		}
		if len(values) != 1 {
			return MemoryQuery{}, false
		}
	}
	m := MemoryQuery{View: v.Get("view"), Category: v.Get("category"), Query: v.Get("q"), After: v.Get("after"), Limit: memoryListDefault}
	if m.View == "" {
		m.View = "active"
	}
	if !validMemoryView(m.View) || !ValidMemoryCategory(m.Category) {
		return m, false
	}
	if len(m.Query) > memoryQueryMaxBytes || strings.ContainsRune(m.Query, 0) || !utf8.ValidString(m.Query) {
		return m, false
	}
	if len(m.After) > 512 || strings.ContainsAny(m.After, "\x00\r\n") {
		return m, false
	}
	if raw := v.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > memoryListMax {
			return m, false
		}
		m.Limit = n
	}
	return m, true
}

func (s *Server) memoryOriginOK(w http.ResponseWriter, q *http.Request) bool {
	if origin := q.Header.Get("Origin"); origin != "" && !s.originAllowed(origin) {
		deny(w, http.StatusForbidden, "Open the Board from its own origin.")
		return false
	}
	return true
}

// serveMemory is GET /api/memory: one page of the owner's memory and the
// honest counts.
func (s *Server) serveMemory(w http.ResponseWriter, q *http.Request) {
	if !s.memoryOriginOK(w, q) {
		return
	}
	src := s.memory.Load()
	if src == nil || src.List == nil {
		deny(w, http.StatusServiceUnavailable, "Project memory is not available in this session.")
		return
	}
	query, ok := parseMemoryQuery(q)
	if !ok {
		deny(w, http.StatusBadRequest, "Invalid memory query.")
		return
	}
	list, err := src.List(q.Context(), query)
	if errors.Is(err, model.ErrInvalid) {
		// A stale or malformed cursor, limit or filter is the request's fault.
		deny(w, http.StatusBadRequest, "Invalid memory query.")
		return
	}
	if err != nil {
		deny(w, http.StatusServiceUnavailable, "Project memory could not be read.")
		return
	}
	for i := range list.Entries {
		list.Entries[i] = memoryEntryForPage(list.Entries[i])
	}
	if list.Entries == nil {
		list.Entries = []MemoryEntry{}
	}
	if !s.allowRead(w, q) {
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// serveMemoryRecord is GET /api/memory/record?id=MEM-…: one record whole.
func (s *Server) serveMemoryRecord(w http.ResponseWriter, q *http.Request) {
	if !s.memoryOriginOK(w, q) {
		return
	}
	src := s.memory.Load()
	if src == nil || src.Record == nil {
		deny(w, http.StatusServiceUnavailable, "Project memory is not available in this session.")
		return
	}
	v := q.URL.Query()
	id := v.Get("id")
	if len(v) != 1 || len(v["id"]) != 1 || !ValidMemoryID(id) {
		deny(w, http.StatusBadRequest, "Invalid memory id.")
		return
	}
	rec, err := src.Record(q.Context(), id)
	if errors.Is(err, model.ErrNotFound) {
		deny(w, http.StatusNotFound, "No such memory record.")
		return
	}
	if err != nil {
		deny(w, http.StatusServiceUnavailable, "The memory record could not be read.")
		return
	}
	if rec.ID != id {
		deny(w, http.StatusNotFound, "No such memory record.")
		return
	}
	rec.MemoryEntry = memoryEntryForPage(rec.MemoryEntry)
	rec.Body = memoryText(rec.Body)
	rec.TombstoneReason = memoryText(rec.TombstoneReason)
	if !s.allowRead(w, q) {
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// memoryFieldsEmpty reports that none of the memory payload fields is set,
// so they cannot ride along on another operation.
func memoryFieldsEmpty(p SettingPayload) bool {
	return p.MemoryRevision == 0 && p.MemoryDigest == "" && p.Category == "" && p.Title == "" && p.Body == ""
}

func validDigest(d string) bool {
	b, err := hex.DecodeString(d)
	return err == nil && len(b) == 32 && d == strings.ToLower(d)
}

// validMemoryPayload admits exactly the fields one memory op uses. The
// per-record compare-and-set is memoryRevision and memoryDigest; the
// capability revision is always 0.
func validMemoryPayload(c Command) bool {
	p := c.Payload
	if c.Target != (Target{Kind: "memory", ID: "project"}) || c.Revision != 0 || c.RunID != "" || c.AttemptID != "" {
		return false
	}
	if !ValidMemoryID(p.Key) || p.MemoryRevision < 0 || !validDigest(p.MemoryDigest) || !ValidMemoryCategory(p.Category) {
		return false
	}
	if p.Value != "" || p.Enabled != nil || p.Provider != "" || p.Model != "" || p.ApprovalID != "" || p.Text != "" {
		return false
	}
	if len(p.Reason) > memoryReasonMaxBytes || !utf8.ValidString(p.Reason) || strings.ContainsRune(p.Reason, 0) {
		return false
	}
	switch c.Op {
	case "memory/confirm":
		// Reason carries the optional rationale.
		return p.Title == "" && p.Body == ""
	case "memory/edit":
		title, body := strings.TrimSpace(p.Title), strings.TrimSpace(p.Body)
		return title != "" && len(p.Title) <= memoryTitleMaxBytes && utf8.ValidString(p.Title) && !strings.ContainsAny(p.Title, "\r\n\x00") &&
			body != "" && len(p.Body) <= memoryBodyMaxBytes && utf8.ValidString(p.Body) && !strings.ContainsRune(p.Body, 0)
	case "memory/reject":
		return p.Title == "" && p.Body == "" && p.Category == ""
	case "memory/tombstone":
		return p.Title == "" && p.Body == "" && p.Category == "" && strings.TrimSpace(p.Reason) != ""
	}
	return false
}

// memoryJournal is what the settings journal keeps of a memory op: the
// record binding and a digest of the owner's text, never the text itself.
// The title, body and reason reach the memory command in memory only, where
// the memory firewall screens them; the journal row is never screened.
type memoryJournal struct {
	Key            string `json:"key"`
	MemoryRevision int64  `json:"memoryRevision"`
	MemoryDigest   string `json:"memoryDigest"`
	Category       string `json:"category,omitempty"`
	Content        string `json:"contentSha256"`
}

func memoryJournalOf(p SettingPayload) memoryJournal {
	raw, _ := json.Marshal([]string{p.Title, p.Body, p.Reason})
	sum := sha256.Sum256(raw)
	return memoryJournal{Key: p.Key, MemoryRevision: p.MemoryRevision, MemoryDigest: p.MemoryDigest, Category: p.Category, Content: hex.EncodeToString(sum[:])}
}

// MemoryJournalValue is the journal value of a memory op.
func MemoryJournalValue(p SettingPayload) string {
	raw, _ := json.Marshal(memoryJournalOf(p))
	return string(raw)
}

// AdmittedMemoryPayload returns the payload the Board admitted, after
// checking it against the journal value the admission recorded.
func AdmittedMemoryPayload(value string, admitted *SettingPayload) (SettingPayload, error) {
	if admitted == nil {
		return SettingPayload{}, errors.New("memory payload is not available")
	}
	var journal memoryJournal
	if err := json.Unmarshal([]byte(value), &journal); err != nil {
		return SettingPayload{}, err
	}
	if journal != memoryJournalOf(*admitted) {
		return SettingPayload{}, errors.New("memory payload differs from its journal")
	}
	return *admitted, nil
}
