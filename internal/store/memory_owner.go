package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
)

// Owner memory reads and the atomic edit (supersede) write. Both editions
// build this file: the Web Board, the TUI Memory view and the CLI call it.

// memoryJSONText guards json_extract against a legacy empty or malformed
// column, which SQLite would otherwise report as a query error.
func memoryJSONText(column string) string {
	return "(CASE WHEN json_valid(" + column + ") THEN " + column + " ELSE '{}' END)"
}

// memoryCategorySQL implements model.MemoryCategoryOf in SQL. A test keeps
// the two in step on a fixture of every branch.
var memoryCategorySQL = "(CASE WHEN json_type(" + memoryJSONText("m.ext_meta_json") + ",'$.category')='text' AND json_extract(" + memoryJSONText("m.ext_meta_json") + ",'$.category') IN ('decision','requirement','preference','architecture','done','note') THEN json_extract(" + memoryJSONText("m.ext_meta_json") + ",'$.category')" +
	" WHEN json_extract(" + memoryJSONText("m.source_json") + ",'$.kind')='egm' THEN 'architecture'" +
	" WHEN m.kind='decision' THEN 'decision' ELSE 'note' END)"

// memorySessionHistorySQL implements model.MemoryRecordV2.IsSessionHistory.
var memorySessionHistorySQL = "(json_extract(" + memoryJSONText("m.source_json") + ",'$.kind')='external'" +
	" OR substr(COALESCE(json_extract(" + memoryJSONText("m.source_json") + ",'$.reference'),''),1,9)='external:'" +
	" OR substr(m.memory_id,1,11)='MEM-IMPORT-')"

// memorySessionSQL hides session-scope rows and session history.
var memorySessionSQL = "(m.scope='session' OR " + memorySessionHistorySQL + ")"

// ownerMemoryVisibleSQL is the owner visibility predicate of
// ReadOperatorReviewMemory. Arguments: actor, project, actor.
const ownerMemoryVisibleSQL = `(m.acl_scope='' OR m.acl_scope=?)
	AND ((m.scope='project' AND m.scope_id=?) OR (m.scope IN ('agent','operator_private') AND m.scope_id=?) OR (m.scope='session' AND m.scope_id<>'') OR (m.scope='task' AND EXISTS(SELECT 1 FROM tasks t WHERE t.project_id=m.project_id AND t.task_id=m.scope_id)))`

// ownerMemoryRetireVisibleSQL is ownerMemoryVisibleSQL for retiring memory:
// a task record stays visible after its task row is gone, so the owner can
// still tombstone it. Arguments: actor, project, actor.
const ownerMemoryRetireVisibleSQL = `(m.acl_scope='' OR m.acl_scope=?)
	AND ((m.scope='project' AND m.scope_id=?) OR (m.scope IN ('agent','operator_private') AND m.scope_id=?) OR (m.scope='session' AND m.scope_id<>'') OR m.scope='task')`

// memoryAwaitingSQL implements model.MemoryAwaitingConfirmation: durable or
// verified agent project memory that is not session history and carries no
// access restriction. Task memory, private memory and ACL-restricted memory
// are never listed or counted as awaiting: the owner cannot confirm them. A
// test keeps the two in step.
// memoryConfirmedSQL is the owner-confirmed set MemoryStatusCounts counts.
const memoryConfirmedSQL = "(m.lifecycle IN ('durable','verified') AND m.authority IN ('operator','policy'))"

var memoryAwaitingSQL = "(m.lifecycle IN ('durable','verified') AND m.authority='agent' AND m.scope='project' AND m.scope_id=m.project_id AND m.acl_scope='' AND NOT " + memorySessionSQL + ")"

// OwnerMemoryFilter selects owner-visible memory rows newest updated first.
type OwnerMemoryFilter struct {
	ProjectID, Actor string                  // Actor = owner principal ID (ACL)
	Lifecycles       []model.MemoryLifecycle // empty = all
	Authorities      []model.MemoryAuthority // empty = all
	Category         model.MemoryCategory    // "" = all; uses memoryCategorySQL
	Query            string
	IncludeSessions  bool
	Awaiting         bool // only memoryAwaitingSQL rows
	AfterUpdated     time.Time
	AfterID          string // keyset cursor, ORDER BY updated_at DESC, memory_id ASC
	Limit            int
}

// ListOwnerMemory applies the owner visibility predicate of
// ReadOperatorReviewMemory (project; agent/operator_private owned by Actor;
// session with scope_id; task that exists; acl_scope empty or Actor) in SQL.
func (s *Store) ListOwnerMemory(ctx context.Context, f OwnerMemoryFilter) ([]model.MemoryRecordV2, error) {
	if f.ProjectID == "" || f.Actor == "" {
		return nil, authz.ErrUnauthorized
	}
	if f.Limit < 1 || f.Limit > 500 || len(f.Query) > 256 || strings.ContainsRune(f.Query, 0) || len(f.AfterID) > 256 || strings.ContainsRune(f.AfterID, 0) {
		return nil, model.ErrInvalid
	}
	if f.Category != "" {
		if _, ok := model.ParseMemoryCategory(string(f.Category)); !ok {
			return nil, model.ErrInvalid
		}
	}
	query := `SELECT m.memory_id FROM memory_records_v2 m WHERE m.project_id=? AND ` + ownerMemoryVisibleSQL
	args := []any{f.ProjectID, f.Actor, f.ProjectID, f.Actor}
	if len(f.Lifecycles) > 0 {
		query += " AND m.lifecycle IN (" + strings.TrimSuffix(strings.Repeat("?,", len(f.Lifecycles)), ",") + ")"
		for _, l := range f.Lifecycles {
			args = append(args, string(l))
		}
	}
	if len(f.Authorities) > 0 {
		query += " AND m.authority IN (" + strings.TrimSuffix(strings.Repeat("?,", len(f.Authorities)), ",") + ")"
		for _, a := range f.Authorities {
			args = append(args, string(a))
		}
	}
	if f.Category != "" {
		query += " AND " + memoryCategorySQL + "=?"
		args = append(args, string(f.Category))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		query += " AND instr(lower(m.title || char(10) || m.body), lower(?))>0"
		args = append(args, q)
	}
	if !f.IncludeSessions {
		query += " AND NOT " + memorySessionSQL
	}
	if f.Awaiting {
		query += " AND " + memoryAwaitingSQL
	}
	if !f.AfterUpdated.IsZero() {
		after := f.AfterUpdated.UTC().Format(time.RFC3339Nano)
		query += " AND (m.updated_at<? OR (m.updated_at=? AND m.memory_id>?))"
		args = append(args, after, after, f.AfterID)
	}
	query += " ORDER BY m.updated_at DESC, m.memory_id ASC LIMIT ?"
	args = append(args, f.Limit)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list owner memory: %w", err)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]model.MemoryRecordV2, 0, len(ids))
	for _, id := range ids {
		rec, err := getMemoryV2(ctx, tx, f.ProjectID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// ReadOwnerMemory reads one record under the owner visibility predicate. An
// unknown or invisible record is model.ErrNotFound; it never discloses which.
func (s *Store) ReadOwnerMemory(ctx context.Context, project, actor, id string) (model.MemoryRecordV2, error) {
	return s.readOwnerMemory(ctx, project, actor, id, ownerMemoryVisibleSQL)
}

// ReadOwnerMemoryToRetire is ReadOwnerMemory for a tombstone: a task record
// whose task row is gone is still found.
func (s *Store) ReadOwnerMemoryToRetire(ctx context.Context, project, actor, id string) (model.MemoryRecordV2, error) {
	return s.readOwnerMemory(ctx, project, actor, id, ownerMemoryRetireVisibleSQL)
}

func (s *Store) readOwnerMemory(ctx context.Context, project, actor, id, visibleSQL string) (model.MemoryRecordV2, error) {
	if project == "" || actor == "" {
		return model.MemoryRecordV2{}, authz.ErrUnauthorized
	}
	if id == "" || len(id) > 256 || strings.ContainsRune(id, 0) {
		return model.MemoryRecordV2{}, model.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	defer tx.Rollback()
	var visible bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_records_v2 m WHERE m.project_id=? AND m.memory_id=? AND `+visibleSQL+`)`, project, id, actor, project, actor).Scan(&visible); err != nil {
		return model.MemoryRecordV2{}, err
	}
	if !visible {
		return model.MemoryRecordV2{}, fmt.Errorf("%w: memory record %s not found", model.ErrNotFound, id)
	}
	return getMemoryV2(ctx, tx, project, id)
}

// MemoryStatusCounts are honest read-only counts of one project's memory.
type MemoryStatusCounts struct {
	Total, SessionHistory, Candidates, Awaiting, Confirmed, ConfirmedBytes int
	ByLifecycle, ByAuthority, ByCategory                                   map[string]int
}

// MemoryStatusCounts counts every row of the project. Confirmed and
// ConfirmedBytes are exactly the contract inventory (durable/verified with
// operator or policy authority); bytes are UTF-8 title plus body.
func (s *Store) MemoryStatusCounts(ctx context.Context, projectID string) (MemoryStatusCounts, error) {
	out := MemoryStatusCounts{ByLifecycle: map[string]int{}, ByAuthority: map[string]int{}, ByCategory: map[string]int{}}
	if s == nil || s.db == nil {
		return out, fmt.Errorf("%w: memory store is unavailable", model.ErrUnavailable)
	}
	if projectID == "" {
		return out, model.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	group := func(query string, into map[string]int) error {
		rows, err := tx.QueryContext(ctx, query, projectID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			var n int
			if err := rows.Scan(&key, &n); err != nil {
				return err
			}
			into[key] = n
		}
		return rows.Err()
	}
	if err = group(`SELECT m.lifecycle, COUNT(*) FROM memory_records_v2 m WHERE m.project_id=? GROUP BY m.lifecycle`, out.ByLifecycle); err != nil {
		return out, fmt.Errorf("count memory by lifecycle: %w", err)
	}
	if err = group(`SELECT m.authority, COUNT(*) FROM memory_records_v2 m WHERE m.project_id=? AND m.lifecycle IN ('durable','verified') GROUP BY m.authority`, out.ByAuthority); err != nil {
		return out, fmt.Errorf("count memory by authority: %w", err)
	}
	if err = group(`SELECT `+memoryCategorySQL+`, COUNT(*) FROM memory_records_v2 m WHERE m.project_id=? AND m.lifecycle IN ('durable','verified') AND NOT `+memorySessionSQL+` GROUP BY 1`, out.ByCategory); err != nil {
		return out, fmt.Errorf("count memory by category: %w", err)
	}
	err = tx.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN `+memorySessionSQL+` AND m.lifecycle NOT IN ('rejected','tombstoned','superseded') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN m.lifecycle='candidate' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN `+memoryAwaitingSQL+` THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN `+memoryConfirmedSQL+` THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN `+memoryConfirmedSQL+` THEN length(CAST(m.title AS BLOB))+length(CAST(m.body AS BLOB)) ELSE 0 END),0)
		FROM memory_records_v2 m WHERE m.project_id=?`, projectID).Scan(&out.Total, &out.SessionHistory, &out.Candidates, &out.Awaiting, &out.Confirmed, &out.ConfirmedBytes)
	if err != nil {
		return out, fmt.Errorf("count memory status: %w", err)
	}
	return out, nil
}

// ReviseMemory supersedes oldID by newRec in ONE transaction: CAS old
// (expectedRevision and expectedDigest) -> lifecycle superseded,
// SupersededBy += newRec.ID; then writes newRec with SupersedesID=[oldID].
// Honors store.WithCommand exactly like UpdateMemory (TargetID == oldID,
// ExpectedVersion == expectedRevision, receipt inserted in the same tx).
// Runs the same firewall as WriteMemoryV2/updateMemoryTx; enqueues outbox.
func (s *Store) ReviseMemory(ctx context.Context, projectID, oldID string, expectedRevision int64, expectedDigest string, newRec model.MemoryRecordV2) (old, revised model.MemoryRecordV2, err error) {
	var zero model.MemoryRecordV2
	if projectID == "" || oldID == "" || expectedDigest == "" || newRec.ID == "" || newRec.ID == oldID || newRec.ProjectID != projectID {
		return zero, zero, model.ErrInvalid
	}
	command, hasCommand := ctx.Value(commandKey{}).(CommandRecord)
	if hasCommand && ((command.ProjectID != projectID && command.TargetProjectID != projectID) || command.TargetID != oldID || command.ExpectedVersion != expectedRevision) {
		return zero, zero, model.ErrConflict
	}
	newRec.SupersedesID = []string{oldID}
	newRec.SupersededBy = nil
	newRec, _, err = security.NewFirewall(security.FirewallConfig{}).AdmitRecord(ctx, newRec)
	if err != nil {
		_ = s.recordMemoryRefusalEvidence(ctx, newRec, err)
		return zero, zero, fmt.Errorf("memory write firewall rejected: %w", err)
	}
	if err = newRec.Validate(); err != nil {
		return zero, zero, fmt.Errorf("memory write rejected: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, zero, fmt.Errorf("begin revise memory: %w", err)
	}
	defer tx.Rollback()
	old, err = s.updateMemoryTx(ctx, tx, projectID, oldID, expectedRevision, func(rec *model.MemoryRecordV2) error {
		if rec.ContentDigest != expectedDigest {
			return fmt.Errorf("%w: memory record %s content changed", model.ErrConflict, oldID)
		}
		rec.Lifecycle = model.MemorySuperseded
		for _, id := range rec.SupersededBy {
			if id == newRec.ID {
				return nil
			}
		}
		rec.SupersededBy = append(rec.SupersededBy, newRec.ID)
		return nil
	})
	if err != nil {
		var refusal *memoryUpdateFirewallRefusal
		if errors.As(err, &refusal) {
			_ = tx.Rollback()
			_ = s.recordMemoryRefusalEvidence(ctx, refusal.record, refusal.cause)
		}
		return zero, zero, err
	}
	if err = s.writeMemoryV2Tx(ctx, tx, newRec); err != nil {
		return zero, zero, err
	}
	if revised, err = getMemoryV2(ctx, tx, projectID, newRec.ID); err != nil {
		return zero, zero, err
	}
	if hasCommand {
		if err = insertCommandReceipt(ctx, tx, command, old.Revision); err != nil {
			return zero, zero, err
		}
	}
	if err = tx.Commit(); err != nil {
		return zero, zero, fmt.Errorf("commit revise memory: %w", err)
	}
	return old, revised, nil
}
