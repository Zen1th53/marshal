package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// WriteMemoryV2 writes a canonical MemoryRecordV2 to memory_records_v2.
// The record is validated before write. The ContentDigest is computed and
// stored by this method — callers must not set it themselves.
func (s *Store) WriteMemoryV2(ctx context.Context, rec model.MemoryRecordV2) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Community refuses a record that holds a secret; Extreme keeps it with
	// the secret removed and the redaction recorded in its metadata.
	rec, _, err := security.NewFirewall(security.FirewallConfig{}).AdmitRecord(ctx, rec)
	if err != nil {
		_ = s.recordMemoryRefusalEvidence(ctx, rec, err)
		return fmt.Errorf("memory write firewall rejected: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin write memory tx: %w", err)
	}
	defer tx.Rollback()
	if err := s.writeMemoryV2Tx(ctx, tx, rec); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit write memory v2: %w", err)
	}
	return nil
}

// writeMemoryV2Tx keeps validation, firewall and outbox identical for callers
// that atomically join a canonical memory write with its permission receipt.
func (s *Store) writeMemoryV2Tx(ctx context.Context, tx *sql.Tx, rec model.MemoryRecordV2) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	rec, _, err := security.NewFirewall(security.FirewallConfig{}).AdmitRecord(ctx, rec)
	if err != nil {
		return fmt.Errorf("memory write firewall rejected: %w", err)
	}

	if err := rec.Validate(); err != nil {
		return fmt.Errorf("memory write rejected: %w", err)
	}

	// Compute and assign content digest.
	rec.ContentDigest = rec.CanonicalDigest()

	sourceJSON, err := json.Marshal(rec.Source)
	if err != nil {
		return fmt.Errorf("%w: encode memory source: %v", model.ErrInvalid, err)
	}

	evidenceIDs := strings.Join(rec.EvidenceIDs, ",")
	supersededBy := strings.Join(rec.SupersededBy, ",")
	supersedes := strings.Join(rec.SupersedesID, ",")
	conflictIDs := strings.Join(rec.ConflictIDs, ",")

	extMetaJSON := []byte("{}")
	if rec.ExtMeta != nil {
		if extMetaJSON, err = json.Marshal(rec.ExtMeta); err != nil {
			return fmt.Errorf("%w: encode ext_meta: %v", model.ErrInvalid, err)
		}
	}

	var validTo any
	if rec.ValidTo != nil {
		validTo = rec.ValidTo.UTC().Format(time.RFC3339Nano)
	}
	var lastVerifiedAt any
	if rec.LastVerifiedAt != nil {
		lastVerifiedAt = rec.LastVerifiedAt.UTC().Format(time.RFC3339Nano)
	}

	now := time.Now().UTC()
	if rec.IngestedAt.IsZero() {
		rec.IngestedAt = now
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO memory_records_v2(
			memory_id, project_id, kind, lifecycle, confidence, authority,
			title, body, content_digest, scope, scope_id,
			source_json, evidence_ids, head_commit, branch_name, worktree_id,
			session_id, run_id,
			observed_at, ingested_at, valid_from, valid_to, last_verified_at,
			revision, superseded_by, supersedes, conflict_ids, acl_scope,
			created_at, updated_at, ext_meta_json
		) VALUES(
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?
		)`,
		rec.ID, rec.ProjectID, string(rec.Kind), string(rec.Lifecycle), string(rec.Confidence), string(rec.Authority),
		rec.Title, rec.Body, rec.ContentDigest, rec.Scope, rec.ScopeID,
		string(sourceJSON), evidenceIDs, rec.HeadCommit, rec.BranchName, rec.WorktreeID,
		rec.SessionID, rec.RunID,
		rec.ObservedAt.UTC().Format(time.RFC3339Nano),
		rec.IngestedAt.UTC().Format(time.RFC3339Nano),
		rec.ValidFrom.UTC().Format(time.RFC3339Nano),
		validTo, lastVerifiedAt,
		rec.Revision, supersededBy, supersedes, conflictIDs, rec.ACLScope,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano),
		rec.UpdatedAt.UTC().Format(time.RFC3339Nano),
		string(extMetaJSON),
	)
	if err != nil {
		return fmt.Errorf("write memory v2: %w", err)
	}

	if err := insertMemoryOutboxTx(ctx, tx, rec.ProjectID, rec.ID, "memory.created", MemoryOutboxPointer{
		MemoryID: rec.ID, Revision: rec.Revision, Lifecycle: rec.Lifecycle, ContentDigest: rec.ContentDigest,
	}); err != nil {
		return err
	}

	return nil
}

// GetMemoryV2 retrieves a single MemoryRecordV2 by project ID and memory ID.
func (s *Store) GetMemoryV2(ctx context.Context, projectID, memoryID string) (model.MemoryRecordV2, error) {
	return getMemoryV2(ctx, s.db, projectID, memoryID)
}

type memoryRowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// getMemoryV2 also permits reads from one consistent migration transaction.
func getMemoryV2(ctx context.Context, reader memoryRowReader, projectID, memoryID string) (model.MemoryRecordV2, error) {
	var (
		rec                                    model.MemoryRecordV2
		kind, lifecycle, confidence, authority string
		sourceJSON, evidenceIDs, extMetaJSON   string
		supersededBy, supersedes, conflictIDs  string
		observedAt, ingestedAt, validFrom      string
		createdAt, updatedAt                   string
		validTo, lastVerifiedAt                sql.NullString
	)
	err := reader.QueryRowContext(ctx, `
		SELECT
			memory_id, project_id, kind, lifecycle, confidence, authority,
			title, body, content_digest, scope, scope_id,
			source_json, evidence_ids, head_commit, branch_name, worktree_id,
			session_id, run_id,
			observed_at, ingested_at, valid_from, valid_to, last_verified_at,
			revision, superseded_by, supersedes, conflict_ids, acl_scope,
			created_at, updated_at, ext_meta_json
		FROM memory_records_v2
		WHERE project_id = ? AND memory_id = ?
	`, projectID, memoryID).Scan(
		&rec.ID, &rec.ProjectID, &kind, &lifecycle, &confidence, &authority,
		&rec.Title, &rec.Body, &rec.ContentDigest, &rec.Scope, &rec.ScopeID,
		&sourceJSON, &evidenceIDs, &rec.HeadCommit, &rec.BranchName, &rec.WorktreeID,
		&rec.SessionID, &rec.RunID,
		&observedAt, &ingestedAt, &validFrom, &validTo, &lastVerifiedAt,
		&rec.Revision, &supersededBy, &supersedes, &conflictIDs, &rec.ACLScope,
		&createdAt, &updatedAt, &extMetaJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory record %s not found", model.ErrNotFound, memoryID)
	}
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("get memory v2: %w", err)
	}

	rec.Kind = model.MemoryKind(kind)
	rec.Lifecycle = model.MemoryLifecycle(lifecycle)
	rec.Confidence = model.MemoryConfidence(confidence)
	rec.Authority = model.MemoryAuthority(authority)

	if err := json.Unmarshal([]byte(sourceJSON), &rec.Source); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("decode source: %w", err)
	}
	if evidenceIDs != "" {
		rec.EvidenceIDs = strings.Split(evidenceIDs, ",")
	}
	if supersededBy != "" {
		rec.SupersededBy = strings.Split(supersededBy, ",")
	}
	if supersedes != "" {
		rec.SupersedesID = strings.Split(supersedes, ",")
	}
	if conflictIDs != "" {
		rec.ConflictIDs = strings.Split(conflictIDs, ",")
	}
	if extMetaJSON != "" && extMetaJSON != "{}" {
		if err := json.Unmarshal([]byte(extMetaJSON), &rec.ExtMeta); err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("decode ext_meta: %w", err)
		}
	}

	parseTS := func(s string) (time.Time, error) {
		return time.Parse(time.RFC3339Nano, s)
	}

	var parseErr error
	if rec.ObservedAt, parseErr = parseTS(observedAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse observed_at: %w", parseErr)
	}
	if rec.IngestedAt, parseErr = parseTS(ingestedAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse ingested_at: %w", parseErr)
	}
	if rec.ValidFrom, parseErr = parseTS(validFrom); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse valid_from: %w", parseErr)
	}
	if rec.CreatedAt, parseErr = parseTS(createdAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse created_at: %w", parseErr)
	}
	if rec.UpdatedAt, parseErr = parseTS(updatedAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse updated_at: %w", parseErr)
	}
	if validTo.Valid {
		t, err := parseTS(validTo.String)
		if err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("parse valid_to: %w", err)
		}
		rec.ValidTo = &t
	}
	if lastVerifiedAt.Valid {
		t, err := parseTS(lastVerifiedAt.String)
		if err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("parse last_verified_at: %w", err)
		}
		rec.LastVerifiedAt = &t
	}

	return rec, nil
}

// GetMemoryV2ByID resolves a globally unique canonical memory ID without
// disclosing content until the caller applies its authorization policy.
func (s *Store) GetMemoryV2ByID(ctx context.Context, memoryID string) (model.MemoryRecordV2, error) {
	if strings.TrimSpace(memoryID) == "" {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory ID is required", model.ErrInvalid)
	}
	var projectID string
	err := s.db.QueryRowContext(ctx, `SELECT project_id FROM memory_records_v2 WHERE memory_id = ?`, memoryID).Scan(&projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory record %s not found", model.ErrNotFound, memoryID)
	}
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("resolve memory project: %w", err)
	}
	return s.GetMemoryV2(ctx, projectID, memoryID)
}

// FindMemoryByDigest retrieves a memory record by its project ID and canonical content digest.
func (s *Store) FindMemoryByDigest(ctx context.Context, projectID, contentDigest string) (model.MemoryRecordV2, error) {
	var (
		rec                                    model.MemoryRecordV2
		kind, lifecycle, confidence, authority string
		sourceJSON, evidenceIDs, extMetaJSON   string
		supersededBy, supersedes, conflictIDs  string
		observedAt, ingestedAt, validFrom      string
		createdAt, updatedAt                   string
		validTo, lastVerifiedAt                sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT
			memory_id, project_id, kind, lifecycle, confidence, authority,
			title, body, content_digest, scope, scope_id,
			source_json, evidence_ids, head_commit, branch_name, worktree_id,
			session_id, run_id,
			observed_at, ingested_at, valid_from, valid_to, last_verified_at,
			revision, superseded_by, supersedes, conflict_ids, acl_scope,
			created_at, updated_at, ext_meta_json
		FROM memory_records_v2
		WHERE project_id = ? AND content_digest = ?
		ORDER BY created_at DESC
		LIMIT 1
	`, projectID, contentDigest).Scan(
		&rec.ID, &rec.ProjectID, &kind, &lifecycle, &confidence, &authority,
		&rec.Title, &rec.Body, &rec.ContentDigest, &rec.Scope, &rec.ScopeID,
		&sourceJSON, &evidenceIDs, &rec.HeadCommit, &rec.BranchName, &rec.WorktreeID,
		&rec.SessionID, &rec.RunID,
		&observedAt, &ingestedAt, &validFrom, &validTo, &lastVerifiedAt,
		&rec.Revision, &supersededBy, &supersedes, &conflictIDs, &rec.ACLScope,
		&createdAt, &updatedAt, &extMetaJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory record with digest %s not found", model.ErrNotFound, contentDigest)
	}
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("find memory by digest: %w", err)
	}

	rec.Kind = model.MemoryKind(kind)
	rec.Lifecycle = model.MemoryLifecycle(lifecycle)
	rec.Confidence = model.MemoryConfidence(confidence)
	rec.Authority = model.MemoryAuthority(authority)

	if err := json.Unmarshal([]byte(sourceJSON), &rec.Source); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("decode source: %w", err)
	}
	if evidenceIDs != "" {
		rec.EvidenceIDs = strings.Split(evidenceIDs, ",")
	}
	if supersededBy != "" {
		rec.SupersededBy = strings.Split(supersededBy, ",")
	}
	if supersedes != "" {
		rec.SupersedesID = strings.Split(supersedes, ",")
	}
	if conflictIDs != "" {
		rec.ConflictIDs = strings.Split(conflictIDs, ",")
	}
	if extMetaJSON != "" && extMetaJSON != "{}" {
		if err := json.Unmarshal([]byte(extMetaJSON), &rec.ExtMeta); err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("decode ext_meta: %w", err)
		}
	}

	parseTS := func(s string) (time.Time, error) {
		return time.Parse(time.RFC3339Nano, s)
	}

	var parseErr error
	if rec.ObservedAt, parseErr = parseTS(observedAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse observed_at: %w", parseErr)
	}
	if rec.IngestedAt, parseErr = parseTS(ingestedAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse ingested_at: %w", parseErr)
	}
	if rec.ValidFrom, parseErr = parseTS(validFrom); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse valid_from: %w", parseErr)
	}
	if rec.CreatedAt, parseErr = parseTS(createdAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse created_at: %w", parseErr)
	}
	if rec.UpdatedAt, parseErr = parseTS(updatedAt); parseErr != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse updated_at: %w", parseErr)
	}
	if validTo.Valid {
		t, err := parseTS(validTo.String)
		if err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("parse valid_to: %w", err)
		}
		rec.ValidTo = &t
	}
	if lastVerifiedAt.Valid {
		t, err := parseTS(lastVerifiedAt.String)
		if err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("parse last_verified_at: %w", err)
		}
		rec.LastVerifiedAt = &t
	}

	return rec, nil
}

// MemoryQueryFilter specifies filtering parameters for memory queries.
type MemoryQueryFilter struct {
	ProjectID string
	Kind      model.MemoryKind
	Lifecycle model.MemoryLifecycle
	Scope     model.MemoryScopeKind
	ScopeID   string
	ActorID   string // for ACL / operator_private scope filtering
	ValidAsOf time.Time
	KnownAt   time.Time
	Limit     int
	// OwnerConfirmed selects only owner-confirmed rows (durable or verified,
	// operator or policy authority), newest updated first. Confirming keeps a
	// record's created_at, so a created_at window would drop old decisions.
	OwnerConfirmed bool
}

// ListAuthorizedMemoryIDs returns only IDs from the caller's already-granted
// scope set. It intentionally does not load titles or bodies: derived
// candidate discovery can enforce authorization before ranking without a
// full canonical-content scan.
func (s *Store) ListAuthorizedMemoryIDs(ctx context.Context, projectID, actorID string, allowedScopeIDs []string) (map[string]struct{}, error) {
	return s.ListAuthorizedMemoryIDsForAudience(ctx, projectID, actorID, allowedScopeIDs, false)
}

// The predicates match MemoryRecordV2.IsSessionHistory plus shared/session sources.
// Malformed source metadata is excluded for workers rather than treated as safe.
const workerMemoryAudiencePredicate = ` AND scope != 'session'
 AND substr(memory_id, 1, 11) != 'MEM-IMPORT-'
 AND CASE WHEN json_valid(source_json) THEN
   coalesce(json_extract(source_json, '$.kind'), '') NOT IN ('external', 'shared_channel')
   AND substr(coalesce(json_extract(source_json, '$.reference'), ''), 1, 9) != 'external:'
 ELSE 0 END`

// ListAuthorizedMemoryIDsForAudience excludes raw session history before candidate discovery for workers.
func (s *Store) ListAuthorizedMemoryIDsForAudience(ctx context.Context, projectID, actorID string, allowedScopeIDs []string, excludeSessionHistory bool) (map[string]struct{}, error) {
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(actorID) == "" || len(allowedScopeIDs) == 0 {
		return nil, fmt.Errorf("%w: project, actor, and allowed scopes are required", model.ErrInvalid)
	}
	query := `SELECT memory_id FROM memory_records_v2 WHERE project_id = ? AND (acl_scope = '' OR acl_scope = ?) AND scope_id IN (`
	args := make([]any, 0, len(allowedScopeIDs)+2)
	args = append(args, projectID, actorID)
	for i, scopeID := range allowedScopeIDs {
		if i > 0 {
			query += ","
		}
		query += "?"
		args = append(args, scopeID)
	}
	query += ")"
	if excludeSessionHistory {
		query += workerMemoryAudiencePredicate
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list authorized memory IDs: %w", err)
	}
	defer rows.Close()
	ids := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan authorized memory ID: %w", err)
		}
		ids[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate authorized memory IDs: %w", err)
	}
	return ids, nil
}

// SearchAuthorizedMemoryIDs provides a bounded canonical fallback while
// disposable lexical projections are cold. Authorization predicates are part
// of the SQL query and only opaque IDs leave the store; canonical content is
// reloaded and gated by MemoryService before ranking. An empty phrase selects
// recent authorized IDs without reading content.
func (s *Store) SearchAuthorizedMemoryIDs(ctx context.Context, projectID, actorID string, allowedScopeIDs []string, phrase string, limit int) ([]string, error) {
	return s.SearchAuthorizedMemoryIDsForAudience(ctx, projectID, actorID, allowedScopeIDs, phrase, limit, false)
}

// SearchAuthorizedMemoryIDsForAudience applies worker history exclusion before the fallback LIMIT.
func (s *Store) SearchAuthorizedMemoryIDsForAudience(ctx context.Context, projectID, actorID string, allowedScopeIDs []string, phrase string, limit int, excludeSessionHistory bool) ([]string, error) {
	phrase = strings.TrimSpace(phrase)
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(actorID) == "" || len(allowedScopeIDs) == 0 {
		return nil, fmt.Errorf("%w: project, actor, and allowed scopes are required", model.ErrInvalid)
	}
	if limit <= 0 || limit > 256 {
		limit = 50
	}
	query := `SELECT memory_id FROM memory_records_v2
		WHERE project_id = ? AND (acl_scope = '' OR acl_scope = ?) AND scope_id IN (`
	args := make([]any, 0, len(allowedScopeIDs)+4)
	args = append(args, projectID, actorID)
	for i, scopeID := range allowedScopeIDs {
		if i > 0 {
			query += ","
		}
		query += "?"
		args = append(args, scopeID)
	}
	query += `)`
	if excludeSessionHistory {
		query += workerMemoryAudiencePredicate
	}
	if phrase != "" {
		query += ` AND instr(lower(memory_id || ' ' || title || ' ' || body), lower(?)) > 0`
		args = append(args, phrase)
	}
	query += ` ORDER BY updated_at DESC, memory_id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("search authorized memory IDs: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan authorized memory search result: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate authorized memory search results: %w", err)
	}
	return ids, nil
}

// ListMemoryV2 queries memory_records_v2 applying strict project and scope boundaries.
func (s *Store) ListMemoryV2(ctx context.Context, filter MemoryQueryFilter) ([]model.MemoryRecordV2, error) {
	if filter.ProjectID == "" {
		return nil, fmt.Errorf("%w: project ID is required for memory query", model.ErrInvalid)
	}

	query := `
		SELECT
			memory_id, project_id, kind, lifecycle, confidence, authority,
			title, body, content_digest, scope, scope_id,
			source_json, evidence_ids, head_commit, branch_name, worktree_id,
			session_id, run_id,
			observed_at, ingested_at, valid_from, valid_to, last_verified_at,
			revision, superseded_by, supersedes, conflict_ids, acl_scope,
			created_at, updated_at, ext_meta_json
		FROM memory_records_v2
		WHERE project_id = ?
	`
	args := []any{filter.ProjectID}

	if filter.Kind != "" {
		query += " AND kind = ?"
		args = append(args, string(filter.Kind))
	}
	if filter.Lifecycle != "" {
		query += " AND lifecycle = ?"
		args = append(args, string(filter.Lifecycle))
	}
	if filter.Scope != "" {
		query += " AND scope = ?"
		args = append(args, string(filter.Scope))
	}
	if filter.ScopeID != "" {
		query += " AND scope_id = ?"
		args = append(args, filter.ScopeID)
	}
	if !filter.KnownAt.IsZero() {
		query += " AND ingested_at <= ?"
		args = append(args, filter.KnownAt.UTC().Format(time.RFC3339Nano))
	}
	if !filter.ValidAsOf.IsZero() {
		asOfStr := filter.ValidAsOf.UTC().Format(time.RFC3339Nano)
		query += " AND valid_from <= ? AND (valid_to IS NULL OR valid_to >= ?)"
		args = append(args, asOfStr, asOfStr)
	}

	if filter.OwnerConfirmed {
		query += " AND lifecycle IN ('durable','verified') AND authority IN ('operator','policy') ORDER BY updated_at DESC, memory_id ASC"
	} else {
		query += " ORDER BY created_at DESC"
	}
	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list memory v2: %w", err)
	}
	defer rows.Close()

	var records []model.MemoryRecordV2
	for rows.Next() {
		var (
			rec                                    model.MemoryRecordV2
			kind, lifecycle, confidence, authority string
			sourceJSON, evidenceIDs, extMetaJSON   string
			supersededBy, supersedes, conflictIDs  string
			observedAt, ingestedAt, validFrom      string
			createdAt, updatedAt                   string
			validTo, lastVerifiedAt                sql.NullString
		)
		err := rows.Scan(
			&rec.ID, &rec.ProjectID, &kind, &lifecycle, &confidence, &authority,
			&rec.Title, &rec.Body, &rec.ContentDigest, &rec.Scope, &rec.ScopeID,
			&sourceJSON, &evidenceIDs, &rec.HeadCommit, &rec.BranchName, &rec.WorktreeID,
			&rec.SessionID, &rec.RunID,
			&observedAt, &ingestedAt, &validFrom, &validTo, &lastVerifiedAt,
			&rec.Revision, &supersededBy, &supersedes, &conflictIDs, &rec.ACLScope,
			&createdAt, &updatedAt, &extMetaJSON,
		)
		if err != nil {
			return nil, fmt.Errorf("scan memory v2 row: %w", err)
		}

		// Enforce ACL and operator-private scope boundaries before disclosure
		scopeObj, err := model.NewMemoryScope(rec.Scope, rec.ScopeID)
		if err == nil {
			if !scopeObj.AllowsRead(filter.ProjectID, filter.ActorID) {
				continue // Skip unauthorized record
			}
		}

		rec.Kind = model.MemoryKind(kind)
		rec.Lifecycle = model.MemoryLifecycle(lifecycle)
		rec.Confidence = model.MemoryConfidence(confidence)
		rec.Authority = model.MemoryAuthority(authority)

		if err := json.Unmarshal([]byte(sourceJSON), &rec.Source); err != nil {
			return nil, fmt.Errorf("decode source: %w", err)
		}
		if evidenceIDs != "" {
			rec.EvidenceIDs = strings.Split(evidenceIDs, ",")
		}
		if supersededBy != "" {
			rec.SupersededBy = strings.Split(supersededBy, ",")
		}
		if supersedes != "" {
			rec.SupersedesID = strings.Split(supersedes, ",")
		}
		if conflictIDs != "" {
			rec.ConflictIDs = strings.Split(conflictIDs, ",")
		}
		if extMetaJSON != "" && extMetaJSON != "{}" {
			if err := json.Unmarshal([]byte(extMetaJSON), &rec.ExtMeta); err != nil {
				return nil, fmt.Errorf("decode ext_meta: %w", err)
			}
		}

		parseTS := func(s string) (time.Time, error) {
			return time.Parse(time.RFC3339Nano, s)
		}

		if rec.ObservedAt, err = parseTS(observedAt); err != nil {
			return nil, fmt.Errorf("parse observed_at: %w", err)
		}
		if rec.IngestedAt, err = parseTS(ingestedAt); err != nil {
			return nil, fmt.Errorf("parse ingested_at: %w", err)
		}
		if rec.ValidFrom, err = parseTS(validFrom); err != nil {
			return nil, fmt.Errorf("parse valid_from: %w", err)
		}
		if rec.CreatedAt, err = parseTS(createdAt); err != nil {
			return nil, fmt.Errorf("parse created_at: %w", err)
		}
		if rec.UpdatedAt, err = parseTS(updatedAt); err != nil {
			return nil, fmt.Errorf("parse updated_at: %w", err)
		}
		if validTo.Valid {
			t, err := parseTS(validTo.String)
			if err != nil {
				return nil, fmt.Errorf("parse valid_to: %w", err)
			}
			rec.ValidTo = &t
		}
		if lastVerifiedAt.Valid {
			t, err := parseTS(lastVerifiedAt.String)
			if err != nil {
				return nil, fmt.Errorf("parse last_verified_at: %w", err)
			}
			rec.LastVerifiedAt = &t
		}

		records = append(records, rec)
	}

	return records, nil
}

// UpdateMemory performs a compare-and-swap (CAS) update on a MemoryRecordV2.
// It verifies that expectedRevision matches the stored record's revision,
// invokes mutator to apply changes, validates the resulting record,
// computes the updated ContentDigest, increments revision, and commits atomically.
func (s *Store) UpdateMemory(ctx context.Context, projectID, memoryID string, expectedRevision int64, mutator func(*model.MemoryRecordV2) error) (model.MemoryRecordV2, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("begin update memory: %w", err)
	}
	defer tx.Rollback()
	rec, err := s.updateMemoryTx(ctx, tx, projectID, memoryID, expectedRevision, mutator)
	if err != nil {
		var refusal *memoryUpdateFirewallRefusal
		if errors.As(err, &refusal) {
			_ = tx.Rollback()
			_ = s.recordMemoryRefusalEvidence(ctx, refusal.record, refusal.cause)
		} else if errors.Is(err, security.ErrSecretDetected) {
			// Record the refusal outside the mutation transaction so the
			// event survives the rollback, without echoing the secret.
			_ = tx.Rollback()
			if current, gErr := s.GetMemoryV2(ctx, projectID, memoryID); gErr == nil {
				_ = s.recordMemoryRefusalEvidence(ctx, current, err)
			}
		}
		return model.MemoryRecordV2{}, err
	}
	if command, ok := ctx.Value(commandKey{}).(CommandRecord); ok {
		if (command.ProjectID != projectID && command.TargetProjectID != projectID) || command.TargetID != memoryID || command.ExpectedVersion != expectedRevision {
			return model.MemoryRecordV2{}, model.ErrConflict
		}
		if err := insertCommandReceipt(ctx, tx, command, rec.Revision); err != nil {
			return model.MemoryRecordV2{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("commit update memory: %w", err)
	}
	return rec, nil
}

type memoryUpdateFirewallRefusal struct {
	record model.MemoryRecordV2
	cause  error
}

func (e *memoryUpdateFirewallRefusal) Error() string {
	return fmt.Sprintf("updated record firewall rejected: %v", e.cause)
}
func (e *memoryUpdateFirewallRefusal) Unwrap() error { return e.cause }

// updateMemoryTx preserves the canonical CAS/firewall/outbox path for batch
// operations whose caller owns the transaction and atomic audit receipts.
func (s *Store) updateMemoryTx(ctx context.Context, tx *sql.Tx, projectID, memoryID string, expectedRevision int64, mutator func(*model.MemoryRecordV2) error) (model.MemoryRecordV2, error) {
	var err error
	// 1. Fetch existing record with row-level lock/transaction
	var (
		rec                                    model.MemoryRecordV2
		kind, lifecycle, confidence, authority string
		sourceJSON, evidenceIDs, extMetaJSON   string
		supersededBy, supersedes, conflictIDs  string
		observedAt, ingestedAt, validFrom      string
		createdAt, updatedAt                   string
		validTo, lastVerifiedAt                sql.NullString
	)
	err = tx.QueryRowContext(ctx, `
		SELECT
			memory_id, project_id, kind, lifecycle, confidence, authority,
			title, body, content_digest, scope, scope_id,
			source_json, evidence_ids, head_commit, branch_name, worktree_id,
			session_id, run_id,
			observed_at, ingested_at, valid_from, valid_to, last_verified_at,
			revision, superseded_by, supersedes, conflict_ids, acl_scope,
			created_at, updated_at, ext_meta_json
		FROM memory_records_v2
		WHERE project_id = ? AND memory_id = ?
	`, projectID, memoryID).Scan(
		&rec.ID, &rec.ProjectID, &kind, &lifecycle, &confidence, &authority,
		&rec.Title, &rec.Body, &rec.ContentDigest, &rec.Scope, &rec.ScopeID,
		&sourceJSON, &evidenceIDs, &rec.HeadCommit, &rec.BranchName, &rec.WorktreeID,
		&rec.SessionID, &rec.RunID,
		&observedAt, &ingestedAt, &validFrom, &validTo, &lastVerifiedAt,
		&rec.Revision, &supersededBy, &supersedes, &conflictIDs, &rec.ACLScope,
		&createdAt, &updatedAt, &extMetaJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory record %s not found", model.ErrNotFound, memoryID)
	}
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("read memory for update: %w", err)
	}

	// 2. CAS revision check
	if rec.Revision != expectedRevision {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory record %s revision mismatch (expected %d, found %d)",
			model.ErrConflict, memoryID, expectedRevision, rec.Revision)
	}

	rec.Kind = model.MemoryKind(kind)
	rec.Lifecycle = model.MemoryLifecycle(lifecycle)
	rec.Confidence = model.MemoryConfidence(confidence)
	rec.Authority = model.MemoryAuthority(authority)

	if err := json.Unmarshal([]byte(sourceJSON), &rec.Source); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("decode source: %w", err)
	}
	if evidenceIDs != "" {
		rec.EvidenceIDs = strings.Split(evidenceIDs, ",")
	}
	if supersededBy != "" {
		rec.SupersededBy = strings.Split(supersededBy, ",")
	}
	if supersedes != "" {
		rec.SupersedesID = strings.Split(supersedes, ",")
	}
	if conflictIDs != "" {
		rec.ConflictIDs = strings.Split(conflictIDs, ",")
	}
	if extMetaJSON != "" && extMetaJSON != "{}" {
		if err := json.Unmarshal([]byte(extMetaJSON), &rec.ExtMeta); err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("decode ext_meta: %w", err)
		}
	}

	parseTS := func(s string) (time.Time, error) {
		return time.Parse(time.RFC3339Nano, s)
	}

	if rec.ObservedAt, err = parseTS(observedAt); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse observed_at: %w", err)
	}
	if rec.IngestedAt, err = parseTS(ingestedAt); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse ingested_at: %w", err)
	}
	if rec.ValidFrom, err = parseTS(validFrom); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse valid_from: %w", err)
	}
	if rec.CreatedAt, err = parseTS(createdAt); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("parse created_at: %w", err)
	}
	if validTo.Valid {
		t, err := parseTS(validTo.String)
		if err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("parse valid_to: %w", err)
		}
		rec.ValidTo = &t
	}
	if lastVerifiedAt.Valid {
		t, err := parseTS(lastVerifiedAt.String)
		if err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("parse last_verified_at: %w", err)
		}
		rec.LastVerifiedAt = &t
	}

	if err := completeOperatorMemoryMutationSnapshot(ctx, &rec, createdAt, updatedAt); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("decode complete memory mutation snapshot: %w", err)
	}
	// 3. Apply mutator
	if err := mutator(&rec); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("mutator error: %w", err)
	}

	// 4. Validate updated record
	if err := rec.Validate(); err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("updated record invalid: %w", err)
	}

	rec, _, err = security.NewFirewall(security.FirewallConfig{}).AdmitRecord(ctx, rec)
	if err != nil {
		return model.MemoryRecordV2{}, &memoryUpdateFirewallRefusal{record: rec, cause: err}
	}

	rec.Revision = expectedRevision + 1
	rec.UpdatedAt = time.Now().UTC()
	rec.ContentDigest = rec.CanonicalDigest()

	// 5. Write back updated record in transaction
	updatedSourceJSON, err := json.Marshal(rec.Source)
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: encode updated source: %v", model.ErrInvalid, err)
	}
	updatedExtMetaJSON := []byte("{}")
	if rec.ExtMeta != nil {
		if updatedExtMetaJSON, err = json.Marshal(rec.ExtMeta); err != nil {
			return model.MemoryRecordV2{}, fmt.Errorf("%w: encode updated ext_meta: %v", model.ErrInvalid, err)
		}
	}

	var updatedValidTo any
	if rec.ValidTo != nil {
		updatedValidTo = rec.ValidTo.UTC().Format(time.RFC3339Nano)
	}
	var updatedLastVerifiedAt any
	if rec.LastVerifiedAt != nil {
		updatedLastVerifiedAt = rec.LastVerifiedAt.UTC().Format(time.RFC3339Nano)
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE memory_records_v2 SET
			kind = ?, lifecycle = ?, confidence = ?, authority = ?,
			title = ?, body = ?, content_digest = ?, scope = ?, scope_id = ?,
			source_json = ?, evidence_ids = ?, head_commit = ?, branch_name = ?, worktree_id = ?,
			session_id = ?, run_id = ?,
			observed_at = ?, ingested_at = ?, valid_from = ?, valid_to = ?, last_verified_at = ?,
			revision = ?, superseded_by = ?, supersedes = ?, conflict_ids = ?, acl_scope = ?,
			updated_at = ?, ext_meta_json = ?
		WHERE project_id = ? AND memory_id = ? AND revision = ?
	`,
		string(rec.Kind), string(rec.Lifecycle), string(rec.Confidence), string(rec.Authority),
		rec.Title, rec.Body, rec.ContentDigest, rec.Scope, rec.ScopeID,
		string(updatedSourceJSON), strings.Join(rec.EvidenceIDs, ","), rec.HeadCommit, rec.BranchName, rec.WorktreeID,
		rec.SessionID, rec.RunID,
		rec.ObservedAt.UTC().Format(time.RFC3339Nano),
		rec.IngestedAt.UTC().Format(time.RFC3339Nano),
		rec.ValidFrom.UTC().Format(time.RFC3339Nano),
		updatedValidTo, updatedLastVerifiedAt,
		rec.Revision, strings.Join(rec.SupersededBy, ","), strings.Join(rec.SupersedesID, ","),
		strings.Join(rec.ConflictIDs, ","), rec.ACLScope,
		rec.UpdatedAt.UTC().Format(time.RFC3339Nano), string(updatedExtMetaJSON),
		projectID, memoryID, expectedRevision,
	)
	if err != nil {
		return model.MemoryRecordV2{}, fmt.Errorf("update memory row: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	if rowsAffected == 0 {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: concurrent modification on memory %s", model.ErrConflict, memoryID)
	}

	eventType := "memory.updated"
	if rec.Lifecycle == model.MemorySuperseded {
		eventType = "memory.superseded"
	} else if rec.Lifecycle == model.MemoryTombstoned {
		eventType = "memory.tombstoned"
	}

	if err := insertMemoryOutboxTx(ctx, tx, projectID, memoryID, eventType, MemoryOutboxPointer{
		MemoryID: rec.ID, Revision: rec.Revision, Lifecycle: rec.Lifecycle, ContentDigest: rec.ContentDigest,
	}); err != nil {
		return model.MemoryRecordV2{}, err
	}

	return rec, nil
}

// SupersedeMemory transitions an existing record to 'superseded', referencing newerID.
func (s *Store) SupersedeMemory(ctx context.Context, projectID, memoryID string, expectedRevision int64, newerID string) (model.MemoryRecordV2, error) {
	return s.UpdateMemory(ctx, projectID, memoryID, expectedRevision, func(m *model.MemoryRecordV2) error {
		m.Lifecycle = model.MemorySuperseded
		if newerID != "" {
			alreadyPresent := false
			for _, id := range m.SupersededBy {
				if id == newerID {
					alreadyPresent = true
					break
				}
			}
			if !alreadyPresent {
				m.SupersededBy = append(m.SupersededBy, newerID)
			}
		}
		return nil
	})
}

// TombstoneMemory marks a memory record as tombstoned with a rationale reason.
func (s *Store) TombstoneMemory(ctx context.Context, projectID, memoryID string, expectedRevision int64, reason string) (model.MemoryRecordV2, error) {
	return s.UpdateMemory(ctx, projectID, memoryID, expectedRevision, func(m *model.MemoryRecordV2) error {
		m.Lifecycle = model.MemoryTombstoned
		if m.ExtMeta == nil {
			m.ExtMeta = make(map[string]any)
		}
		m.ExtMeta["tombstone_reason"] = reason
		return nil
	})
}

type RetrievalReceiptRecord struct {
	ReceiptID       string    `json:"receipt_id"`
	ProjectID       string    `json:"project_id"`
	CallerID        string    `json:"caller_id"`
	QueryText       string    `json:"query_text"`
	QueryDigest     string    `json:"query_digest"`
	AllowedScopes   []string  `json:"allowed_scopes"`
	CurrentHead     string    `json:"current_head"`
	CurrentBranch   string    `json:"current_branch"`
	MaxRecords      int       `json:"max_records"`
	MaxBytes        int       `json:"max_bytes"`
	ConsumedBytes   int       `json:"consumed_bytes"`
	DecisionsJSON   string    `json:"decisions_json"`
	RunID           string    `json:"run_id"`
	TaskID          string    `json:"task_id"`
	Provider        string    `json:"provider"`
	DeniedCount     int       `json:"denied_count"`
	EvidenceIDs     []string  `json:"evidence_ids,omitempty"`
	OutcomeMemoryID string    `json:"outcome_memory_id,omitempty"`
	OutcomeStatus   string    `json:"outcome_status,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

func (s *Store) WriteRetrievalReceipt(ctx context.Context, r RetrievalReceiptRecord) error {
	if r.ReceiptID == "" || r.ProjectID == "" || r.CallerID == "" {
		return fmt.Errorf("%w: receipt_id, project_id, and caller_id are required", model.ErrInvalid)
	}
	scopesJSON, err := json.Marshal(r.AllowedScopes)
	if err != nil {
		return fmt.Errorf("encode retrieval receipt scopes: %w", err)
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	query := `
		INSERT INTO memory_retrieval_receipts(
			receipt_id, project_id, caller_id, query_text, query_digest, allowed_scopes,
			current_head, current_branch, max_records, max_bytes, consumed_bytes,
			decisions_json, run_id, task_id, provider, denied_count,
			evidence_ids, outcome_memory_id, outcome_status, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	_, err = s.db.ExecContext(ctx, query,
		r.ReceiptID, r.ProjectID, r.CallerID, r.QueryText, r.QueryDigest, string(scopesJSON),
		r.CurrentHead, r.CurrentBranch, r.MaxRecords, r.MaxBytes, r.ConsumedBytes,
		r.DecisionsJSON, r.RunID, r.TaskID, r.Provider, r.DeniedCount,
		strings.Join(r.EvidenceIDs, ","), r.OutcomeMemoryID, r.OutcomeStatus, r.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return fmt.Errorf("write retrieval receipt: %w", err)
	}
	return nil
}

func (s *Store) GetRetrievalReceipt(ctx context.Context, projectID, receiptID string) (RetrievalReceiptRecord, error) {
	query := `
		SELECT receipt_id, project_id, caller_id, query_text, query_digest, allowed_scopes,
		       current_head, current_branch, max_records, max_bytes, consumed_bytes,
		       decisions_json, run_id, task_id, provider, denied_count,
		       evidence_ids, outcome_memory_id, outcome_status, created_at
		FROM memory_retrieval_receipts
		WHERE project_id = ? AND receipt_id = ?
	`
	var r RetrievalReceiptRecord
	var scopesJSON, evidenceIDs, createdAtStr string
	err := s.db.QueryRowContext(ctx, query, projectID, receiptID).Scan(
		&r.ReceiptID, &r.ProjectID, &r.CallerID, &r.QueryText, &r.QueryDigest, &scopesJSON,
		&r.CurrentHead, &r.CurrentBranch, &r.MaxRecords, &r.MaxBytes, &r.ConsumedBytes,
		&r.DecisionsJSON, &r.RunID, &r.TaskID, &r.Provider, &r.DeniedCount,
		&evidenceIDs, &r.OutcomeMemoryID, &r.OutcomeStatus, &createdAtStr,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return RetrievalReceiptRecord{}, model.ErrNotFound
		}
		return RetrievalReceiptRecord{}, fmt.Errorf("get retrieval receipt: %w", err)
	}
	if err := json.Unmarshal([]byte(scopesJSON), &r.AllowedScopes); err != nil {
		return RetrievalReceiptRecord{}, fmt.Errorf("decode retrieval receipt scopes: %w", err)
	}
	if evidenceIDs != "" {
		r.EvidenceIDs = strings.Split(evidenceIDs, ",")
	}
	r.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAtStr)
	if err != nil {
		return RetrievalReceiptRecord{}, fmt.Errorf("parse retrieval receipt timestamp: %w", err)
	}
	return r, nil
}

func (s *Store) LinkRetrievalReceiptsForRun(ctx context.Context, projectID, runID, outcomeMemoryID, outcomeStatus string, evidenceIDs []string) error {
	if projectID == "" || runID == "" || outcomeMemoryID == "" || outcomeStatus == "" {
		return fmt.Errorf("%w: project, run, outcome memory, and status are required", model.ErrInvalid)
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE memory_retrieval_receipts
		SET evidence_ids = ?, outcome_memory_id = ?, outcome_status = ?
		WHERE project_id = ? AND run_id = ?
	`, strings.Join(evidenceIDs, ","), outcomeMemoryID, outcomeStatus, projectID, runID)
	if err != nil {
		return fmt.Errorf("link retrieval receipt outcome: %w", err)
	}
	return nil
}

func (s *Store) PruneRetrievalReceipts(ctx context.Context, projectID string, before time.Time) (int64, error) {
	if projectID == "" || before.IsZero() {
		return 0, fmt.Errorf("%w: project and retention cutoff are required", model.ErrInvalid)
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM memory_retrieval_receipts WHERE project_id = ? AND created_at < ?`, projectID, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, fmt.Errorf("prune retrieval receipts: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read pruned receipt count: %w", err)
	}
	return count, nil
}

func (s *Store) recordMemoryRefusalEvidence(ctx context.Context, rec model.MemoryRecordV2, refusalErr error) error {
	projectID := rec.ProjectID
	if redaction.DetectSecret(projectID) != "" {
		projectID = "[REDACTED]"
	}
	if len(projectID) > maxEvidenceAuditValue {
		projectID = projectID[:maxEvidenceAuditValue]
	}

	memID := rec.ID
	if redaction.DetectSecret(memID) != "" {
		memID = "[REDACTED]"
	}
	if len(memID) > maxEvidenceAuditValue {
		memID = memID[:maxEvidenceAuditValue]
	}

	taskID := ""
	if rec.Scope == "task" && redaction.DetectSecret(rec.ScopeID) == "" && len(rec.ScopeID) <= maxEvidenceAuditValue {
		taskID = rec.ScopeID
	}

	reason := refusalErr.Error()
	reason = redaction.RedactContent(reason, nil)
	if len(reason) > 250 {
		reason = reason[:250]
	}

	data := map[string]any{
		"action":            "memory.refused",
		"memory_id":         memID,
		"reason":            reason,
		"target_project_id": projectID,
	}
	if rec.Kind != "" {
		data["kind"] = string(rec.Kind)
	}
	if rec.Lifecycle != "" {
		data["lifecycle"] = string(rec.Lifecycle)
	}

	return s.recordEvidenceEventWithDetails(ctx, "memory.secret.refused", projectID, taskID, "", data)
}
