package store

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// ErrManualAttemptExists means the request already identifies a saved attempt.
var ErrManualAttemptExists = errors.New("manual attempt request already exists")

const manualAttemptSchema = `CREATE TABLE IF NOT EXISTS marshal_manual_attempts (
		project_id TEXT NOT NULL,
		request_id TEXT NOT NULL,
		run_id TEXT NOT NULL,
		task_id TEXT NOT NULL,
		stage TEXT NOT NULL,
		phase TEXT NOT NULL,
		started_ns INTEGER NOT NULL,
		deadline_ns INTEGER NOT NULL,
		finished_ns INTEGER NOT NULL DEFAULT 0,
		outcome TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (project_id, request_id)
	);
	CREATE INDEX IF NOT EXISTS marshal_manual_attempts_run ON marshal_manual_attempts(project_id, run_id, started_ns DESC);
	CREATE TABLE IF NOT EXISTS marshal_manual_build_ends (
		project_id TEXT NOT NULL,
		request_id TEXT NOT NULL,
		run_id TEXT NOT NULL,
		reason TEXT NOT NULL,
		PRIMARY KEY (project_id, run_id, request_id)
	);`

// SaveManualBuildEnd saves why a build failed or was stopped at its limit.
// The caller has taken secrets out of reason.
func (s *Store) SaveManualBuildEnd(ctx context.Context, project, run, request, reason string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO marshal_manual_build_ends (project_id, request_id, run_id, reason)
		VALUES (?, ?, ?, ?) ON CONFLICT(project_id, run_id, request_id) DO UPDATE SET reason=excluded.reason`, project, request, run, reason)
	return err
}

// ManualBuildEnds are the saved reasons of run's builds, by request.
func (s *Store) ManualBuildEnds(ctx context.Context, project, run string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT request_id, reason FROM marshal_manual_build_ends WHERE project_id=? AND run_id=?`, project, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ends := map[string]string{}
	for rows.Next() {
		var request, reason string
		if err := rows.Scan(&request, &reason); err != nil {
			return nil, err
		}
		ends[request] = reason
	}
	return ends, rows.Err()
}

func (s *Store) StartManualAttempt(ctx context.Context, project string, a marshal.ManualAttempt) error {
	var deadline int64
	if !a.Deadline.IsZero() {
		deadline = a.Deadline.UnixNano()
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO marshal_manual_attempts
		(project_id, request_id, run_id, task_id, stage, phase, started_ns, deadline_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(project_id, request_id) DO NOTHING`, project, a.RequestID, a.RunID, a.TaskID, a.Stage, a.Phase, a.Started.UnixNano(), deadline)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrManualAttemptExists
	}
	return nil
}

// StartManualReviewTurn starts the deadline after the request gets a review slot.
func (s *Store) StartManualReviewTurn(ctx context.Context, project, request string, deadline time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE marshal_manual_attempts SET phase=?, deadline_ns=?
		WHERE project_id=? AND request_id=? AND finished_ns=0`, "reviewing hand-in", deadline.UnixNano(), project, request)
	return err
}

func (s *Store) SetManualAttemptPhase(ctx context.Context, project, request, phase string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE marshal_manual_attempts SET phase=?
		WHERE project_id=? AND request_id=? AND finished_ns=0`, phase, project, request)
	return err
}

// SetManualAttemptOutcome saves how an attempt is going to end while it still
// settles, so a crash in between does not lose it.
func (s *Store) SetManualAttemptOutcome(ctx context.Context, project, request, outcome string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE marshal_manual_attempts SET outcome=?
		WHERE project_id=? AND request_id=? AND finished_ns=0`, outcome, project, request)
	return err
}

func (s *Store) FinishManualAttempt(ctx context.Context, project, request, outcome string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE marshal_manual_attempts SET outcome=?, finished_ns=?
		WHERE project_id=? AND request_id=? AND finished_ns=0`, outcome, at.UnixNano(), project, request)
	return err
}

func (s *Store) ManualAttempts(ctx context.Context, project, run string) ([]marshal.ManualAttempt, error) {
	query := `SELECT request_id, run_id, task_id, stage, phase, started_ns, deadline_ns, finished_ns, outcome
		FROM marshal_manual_attempts WHERE project_id=? AND run_id=? ORDER BY started_ns DESC, rowid DESC`
	args := []any{project, run}
	if run == "" {
		query = `SELECT request_id, run_id, task_id, stage, phase, started_ns, deadline_ns, finished_ns, outcome
			FROM marshal_manual_attempts WHERE project_id=? AND finished_ns=0 ORDER BY started_ns, rowid`
		args = args[:1]
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var attempts []marshal.ManualAttempt
	for rows.Next() {
		var a marshal.ManualAttempt
		var start, deadline, finish int64
		if err := rows.Scan(&a.RequestID, &a.RunID, &a.TaskID, &a.Stage, &a.Phase, &start, &deadline, &finish, &a.Outcome); err != nil {
			return nil, err
		}
		a.Started = time.Unix(0, start).UTC()
		if deadline != 0 {
			a.Deadline = time.Unix(0, deadline).UTC()
		}
		if finish != 0 {
			a.Finished = time.Unix(0, finish).UTC()
		}
		attempts = append(attempts, a)
	}
	return attempts, rows.Err()
}
