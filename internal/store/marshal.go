package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// MarshalRecord carries a stored value and its revision for guarded updates.
type MarshalRecord[T any] = viewdata.MarshalRecord[T]

func marshalWrite[T any](ctx context.Context, s *Store, table string, keys []string, values []any, value T, expected int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	next, err := marshalWriteTx(ctx, tx, table, keys, values, value, expected)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return next, nil
}

func marshalWriteTx[T any](ctx context.Context, tx *sql.Tx, table string, keys []string, values []any, value T, expected int64) (int64, error) {
	if expected < 0 {
		return 0, fmt.Errorf("%w: negative revision", model.ErrInvalid)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	where := make([]string, len(keys))
	for i, k := range keys {
		where[i] = k + " = ?"
	}
	var current int64
	err = tx.QueryRowContext(ctx, "SELECT revision FROM "+table+" WHERE "+strings.Join(where, " AND "), values...).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if current != expected {
		return 0, fmt.Errorf("%w: %s revision %d, expected %d", model.ErrConflict, table, current, expected)
	}
	if current > 0 && (table == "marshal_runs" || table == "marshal_tasks") {
		var previous string
		if err := tx.QueryRowContext(ctx, "SELECT data_json FROM "+table+" WHERE "+strings.Join(where, " AND "), values...).Scan(&previous); err != nil {
			return 0, err
		}
		if err := checkTaskSnapshotWriteForPlan([]byte(previous), value, ctx.Value(marshalPlanRebindKey{}) == true); err != nil {
			return 0, err
		}
	}
	next := current + 1
	if current == 0 {
		cols := append(append([]string{}, keys...), "revision", "data_json")
		args := append(append([]any{}, values...), next, string(data))
		marks := make([]string, len(args))
		for i := range marks {
			marks[i] = "?"
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+table+" ("+strings.Join(cols, ",")+") VALUES ("+strings.Join(marks, ",")+")", args...)
	} else {
		args := append([]any{next, string(data)}, values...)
		args = append(args, current)
		result, updateErr := tx.ExecContext(ctx, "UPDATE "+table+" SET revision = ?, data_json = ? WHERE "+strings.Join(where, " AND ")+" AND revision = ?", args...)
		if updateErr != nil {
			err = updateErr
		} else {
			var n int64
			n, err = result.RowsAffected()
			if err == nil && n != 1 {
				err = fmt.Errorf("%w: concurrent %s update", model.ErrConflict, table)
			}
		}
	}
	if err != nil {
		return 0, fmt.Errorf("write %s: %w", table, err)
	}
	return next, nil
}

func marshalInsert[T any](ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, table string, keys []string, values []any, value T) (int64, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return 0, fmt.Errorf("marshal record: %w", err)
	}
	cols := append(append([]string{}, keys...), "revision", "data_json")
	args := append(append([]any{}, values...), int64(1), string(data))
	marks := make([]string, len(args))
	for i := range marks {
		marks[i] = "?"
	}
	result, err := db.ExecContext(ctx, "INSERT INTO "+table+" ("+strings.Join(cols, ",")+") VALUES ("+strings.Join(marks, ",")+") ON CONFLICT DO NOTHING", args...)
	if err != nil {
		return 0, fmt.Errorf("insert %s: %w", table, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, fmt.Errorf("%w: %s attempt already exists", model.ErrConflict, table)
	}
	return 1, nil
}

func marshalRead[T any](ctx context.Context, s *Store, table string, keys []string, values []any) (MarshalRecord[T], error) {
	var out MarshalRecord[T]
	where := make([]string, len(keys))
	for i, k := range keys {
		where[i] = k + " = ?"
	}
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT revision, data_json FROM "+table+" WHERE "+strings.Join(where, " AND "), values...).Scan(&out.Revision, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return out, fmt.Errorf("%w: %s", model.ErrNotFound, table)
	}
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal([]byte(data), &out.Value); err != nil {
		return out, fmt.Errorf("decode %s: %w", table, err)
	}
	return out, nil
}

// SetMarshalRun saves a run only when its revision matches the caller's view.
func (s *Store) SetMarshalRun(ctx context.Context, projectID, runID string, run marshal.Run, expected int64) (int64, error) {
	if projectID == "" || runID == "" || run.PlanID == "" || run.PlanVersion < 1 || run.Settings.Validate() != nil {
		return 0, fmt.Errorf("%w: invalid marshal run", model.ErrInvalid)
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return 0, fmt.Errorf("%w: %w", model.ErrInvalid, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := checkMarshalSlots(run); err != nil {
		return 0, err
	}
	if err := recordMarshalRecoveryTx(ctx, tx, projectID, runID, run, expected); err != nil {
		return 0, err
	}
	next, err := marshalWriteTx(ctx, tx, "marshal_runs", []string{"run_id", "project_id"}, []any{runID, projectID}, run, expected)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return next, err
	}
	s.notifyMarshalChanged(ctx, projectID, runID)
	return next, nil
}

// GetMarshalRun loads the durable state needed to resume a run.
func (s *Store) GetMarshalRun(ctx context.Context, projectID, runID string) (MarshalRecord[marshal.Run], error) {
	out, err := marshalRead[marshal.Run](ctx, s, "marshal_runs", []string{"run_id", "project_id"}, []any{runID, projectID})
	if err != nil {
		return out, err
	}
	if err := out.Value.ValidateReviewPolicy(); err != nil {
		return out, err
	}
	return out, nil
}

// LatestMarshalRun returns the newest resumable run for a project, falling
// back to the newest closed run. Superseded drafts remain readable by ID.
func (s *Store) LatestMarshalRun(ctx context.Context, projectID string) (string, MarshalRecord[marshal.Run], error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.run_id, r.revision, r.data_json FROM marshal_runs r
		WHERE r.project_id = ? AND (json_extract(r.data_json, '$.State') IS NOT ? OR `+currentMarshalDraft+`)
		ORDER BY r.rowid DESC`, projectID, marshal.Drafting)
	if err != nil {
		return "", MarshalRecord[marshal.Run]{}, err
	}
	defer rows.Close()
	var closedID string
	var closed MarshalRecord[marshal.Run]
	for rows.Next() {
		var runID, data string
		var record MarshalRecord[marshal.Run]
		if err := rows.Scan(&runID, &record.Revision, &data); err != nil {
			return "", MarshalRecord[marshal.Run]{}, err
		}
		if err := json.Unmarshal([]byte(data), &record.Value); err != nil {
			return "", MarshalRecord[marshal.Run]{}, fmt.Errorf("decode marshal run: %w", err)
		}
		if record.Value.State != marshal.Closed {
			if err := record.Value.ValidateReviewPolicy(); err != nil {
				return runID, record, err
			}
			return runID, record, nil
		}
		if closedID == "" {
			closedID, closed = runID, record
		}
	}
	if err := rows.Err(); err != nil {
		return "", MarshalRecord[marshal.Run]{}, err
	}
	if closedID == "" {
		return "", MarshalRecord[marshal.Run]{}, fmt.Errorf("%w: marshal_runs", model.ErrNotFound)
	}
	if err := closed.Value.ValidateReviewPolicy(); err != nil {
		return closedID, closed, err
	}
	return closedID, closed, nil
}

// SetMarshalTask guards task updates against stale run workers.
func (s *Store) SetMarshalTask(ctx context.Context, runID string, task marshal.Task, expected int64) (int64, error) {
	if runID == "" || task.PlanTaskID == "" {
		return 0, fmt.Errorf("%w: missing task identity", model.ErrInvalid)
	}
	return marshalWrite(ctx, s, "marshal_tasks", []string{"run_id", "task_id"}, []any{runID, task.PlanTaskID}, task, expected)
}

// GetMarshalTask loads the latest stored task state.
func (s *Store) GetMarshalTask(ctx context.Context, runID, taskID string) (MarshalRecord[marshal.Task], error) {
	return marshalRead[marshal.Task](ctx, s, "marshal_tasks", []string{"run_id", "task_id"}, []any{runID, taskID})
}

// SetMarshalHandIn records evidence once per attempt so later writes cannot replace it.
func (s *Store) SetMarshalHandIn(ctx context.Context, runID, taskID string, attempt int, handin marshal.HandIn) (int64, error) {
	if runID == "" || taskID == "" || attempt < 1 {
		return 0, fmt.Errorf("%w: invalid hand-in identity", model.ErrInvalid)
	}
	return marshalInsert(ctx, s.db, "marshal_handins", []string{"run_id", "task_id", "attempt"}, []any{runID, taskID, attempt}, handin)
}

// GetMarshalHandIn retrieves the evidence recorded for an attempt.
func (s *Store) GetMarshalHandIn(ctx context.Context, runID, taskID string, attempt int) (MarshalRecord[marshal.HandIn], error) {
	return marshalRead[marshal.HandIn](ctx, s, "marshal_handins", []string{"run_id", "task_id", "attempt"}, []any{runID, taskID, attempt})
}

// SetMarshalReview records a decision once per attempt so it cannot be revised in place.
func (s *Store) SetMarshalReview(ctx context.Context, runID, taskID string, attempt int, review marshal.Review) (int64, error) {
	if runID == "" || taskID == "" || attempt < 1 {
		return 0, fmt.Errorf("%w: invalid review identity", model.ErrInvalid)
	}
	return marshalInsert(ctx, s.db, "marshal_reviews", []string{"run_id", "task_id", "attempt"}, []any{runID, taskID, attempt}, storedReview{review, review.Model})
}

// GetMarshalReview retrieves the decision recorded for an attempt.
func (s *Store) GetMarshalReview(ctx context.Context, runID, taskID string, attempt int) (MarshalRecord[marshal.Review], error) {
	stored, err := marshalRead[storedReview](ctx, s, "marshal_reviews", []string{"run_id", "task_id", "attempt"}, []any{runID, taskID, attempt})
	stored.Value.Review.Model = stored.Value.ReviewerModel
	return MarshalRecord[marshal.Review]{Value: stored.Value.Review, Revision: stored.Revision}, err
}

// storedReview is a review as it is kept. The model that Marshal started it on
// is not part of the review's own JSON, because a model's answer is read as that.
type storedReview struct {
	marshal.Review
	ReviewerModel string `json:",omitempty"`
}

// GetMarshalSettings returns project settings or defaults before the first write.
func (s *Store) GetMarshalSettings(ctx context.Context, projectID string) (MarshalRecord[marshal.Settings], error) {
	if projectID == "" {
		return MarshalRecord[marshal.Settings]{}, fmt.Errorf("%w: missing project", model.ErrInvalid)
	}
	out, err := marshalRead[marshal.Settings](ctx, s, "marshal_settings", []string{"project_id"}, []any{projectID})
	if errors.Is(err, model.ErrNotFound) {
		out = MarshalRecord[marshal.Settings]{Value: marshal.DefaultSettings()}
		out.Value.WorkMode = marshal.ProjectWorkMode(out.Value.WorkMode)
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := out.Value.ReviewPolicy.Validate(); err != nil {
		return out, err
	}
	out.Value.WorkMode = marshal.ProjectWorkMode(out.Value.WorkMode)
	return out, nil
}

// SetMarshalSettings validates and updates project settings by revision.
func (s *Store) SetMarshalSettings(ctx context.Context, projectID string, settings marshal.Settings, expected int64) (int64, error) {
	return s.SetMarshalSettingsAs(ctx, projectID, settings, expected, "system")
}

// MarshalLastAttempt keeps replacement revisions from overwriting archived evidence.
func (s *Store) MarshalLastAttempt(ctx context.Context, runID, taskID string) (int, error) {
	var attempt int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(attempt),0) FROM (SELECT attempt FROM marshal_handins WHERE run_id=? AND task_id=? UNION ALL SELECT attempt FROM marshal_reviews WHERE run_id=? AND task_id=?)`, runID, taskID, runID, taskID).Scan(&attempt)
	return attempt, err
}

// checkMarshalSlots refuses worker slot accounting that releases capacity or
// stages a result without a proved exit.
func checkMarshalSlots(run marshal.Run) error {
	if err := run.ValidateSlots(); err != nil {
		return fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}
	return nil
}

// MarshalUnfinishedRuns lists runs with a lifecycle operation, a pending
// command, an active worker slot, an unacknowledged worker release, or a
// final refusal/repair that may need reconciliation after an upgrade. A check of
// the owner that is said to run counts too: only a start can close it.
func (s *Store) MarshalUnfinishedRuns(ctx context.Context, projectID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.run_id FROM marshal_runs r JOIN marshal_run_compatibility c ON c.project_id=r.project_id AND c.run_id=r.run_id AND c.protocol_version=1 WHERE r.project_id=? AND (
        (json_extract(r.data_json,'$.State') <> 'closed' AND
         (json_extract(r.data_json,'$.FinalFixTask') <> '' OR json_array_length(r.data_json,'$.Pause.RefusedPoints') > 0))
        OR json_extract(r.data_json,'$.Operation') IS NOT NULL OR EXISTS (SELECT 1 FROM json_each(r.data_json,'$.Tasks') task WHERE json_extract(task.value,'$.OwnerCheckState')='running') OR EXISTS (SELECT 1 FROM json_each(r.data_json,'$.Commands') command WHERE json_extract(command.value,'$.State') IN ('queued','applying','reconciling')) OR EXISTS (SELECT 1 FROM json_each(r.data_json,'$.Slots') slot WHERE json_extract(slot.value,'$.State') IN ('reserved','running','held','staged') OR (json_extract(slot.value,'$.State')='released' AND COALESCE(json_extract(slot.value,'$.Acked'),0)=0))) ORDER BY r.rowid`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
