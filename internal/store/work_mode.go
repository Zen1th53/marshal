package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// Goal contracts in a runtime's single-project database may use the canonical
// repository identity, or have an empty project ID in older databases.
const workModeGoalProject = `(g.project_id = $project OR (
	(SELECT COUNT(*) FROM projects) = 1 AND EXISTS (SELECT 1 FROM projects WHERE project_id = $project)
	AND NOT EXISTS (SELECT 1 FROM projects WHERE project_id = g.project_id)))`

// ProjectNeedsWorkModeChoice reports whether the project has neither saved
// settings nor any durable goal or run history.
func (s *Store) ProjectNeedsWorkModeChoice(ctx context.Context, projectID string) (bool, error) {
	var needsChoice bool
	err := s.db.QueryRowContext(ctx, `SELECT NOT (
		EXISTS (SELECT 1 FROM marshal_settings WHERE project_id = $project)
		OR EXISTS (SELECT 1 FROM marshal_runs WHERE project_id = $project)
		OR EXISTS (SELECT 1 FROM worker_runs r JOIN tasks t ON t.task_id = r.task_id WHERE t.project_id = $project)
		OR EXISTS (SELECT 1 FROM goal_contracts g WHERE `+workModeGoalProject+`)
	)`, sql.Named("project", projectID)).Scan(&needsChoice)
	return needsChoice, err
}

// A stored draft can be approved only while its exact plan version is current.
// Other live runs can continue independently of the active plan pointer.
const currentMarshalDraft = `EXISTS (
	SELECT 1 FROM execution_plans p JOIN execution_plan_active a
		ON a.project_id = p.project_id AND a.plan_id = p.plan_id AND a.version = p.version
	WHERE p.plan_id = json_extract(r.data_json, '$.PlanID')
		AND p.version = json_extract(r.data_json, '$.PlanVersion')
		AND p.state = 'READY'
)`

// HasActiveGoalOrRun reports the work-mode lock for settings views. Writers
// perform the same checks inside their immediate SQLite transaction.
func (s *Store) HasActiveGoalOrRun(ctx context.Context, projectID string) (bool, error) {
	return hasActiveGoalOrRun(ctx, s.db, projectID)
}

type workModeReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func hasActiveGoalOrRun(ctx context.Context, db workModeReader, projectID string) (bool, error) {
	f, err := openWorkModeLock(ctx, db, projectID, false)
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	var active bool
	err = db.QueryRowContext(ctx, `SELECT
		EXISTS (
			SELECT 1 FROM marshal_runs r WHERE r.project_id = $project
			AND COALESCE(json_extract(r.data_json, '$.State'), '') <> $closed
			AND (json_extract(r.data_json, '$.State') IS NOT $drafting OR `+currentMarshalDraft+`)
			AND NOT (
				COALESCE(json_extract(r.data_json, '$.Settings.work_mode'), '') = 'manual'
				AND EXISTS (SELECT 1 FROM execution_plans p JOIN goal_terminations t ON t.goal_id=p.goal_id
					WHERE p.plan_id=json_extract(r.data_json, '$.PlanID')
					AND p.version=json_extract(r.data_json, '$.PlanVersion') AND t.state='CANCELLED')
			)
		)
		OR EXISTS (
			SELECT 1 FROM goal_active a JOIN goal_contracts g
				ON g.goal_id = a.active_goal_id AND g.revision = a.active_revision
			WHERE `+workModeGoalProject+`
			AND COALESCE(json_extract(g.intake_json, '$.confirmation'), '') <> $cancelled
			AND NOT EXISTS (
				SELECT 1 FROM goal_terminations t
				WHERE t.session_id = a.session_id AND t.goal_id = g.goal_id
					AND (t.revision = g.revision OR t.state = 'CANCELLED')
			)
			AND NOT EXISTS (
				SELECT 1 FROM execution_plans p JOIN marshal_runs r
					ON r.project_id = $project AND json_extract(r.data_json, '$.PlanID') = p.plan_id
						AND json_extract(r.data_json, '$.PlanVersion') = p.version
				WHERE p.goal_id = g.goal_id AND p.goal_revision = g.revision
					AND json_extract(r.data_json, '$.State') = $closed
			)
		)`, sql.Named("project", projectID), sql.Named("closed", marshal.Closed), sql.Named("drafting", marshal.Drafting),
		sql.Named("cancelled", model.ConfirmationCancelled)).Scan(&active)
	return active, err
}

func checkWorkModeUnlocked(ctx context.Context, tx *sql.Tx, projectID string) error {
	active, err := hasActiveGoalOrRun(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if active {
		return marshal.ErrWorkModeLocked
	}
	return nil
}

// BeginWorkModeActivity reserves work mode for work without an active goal or
// run to represent it, such as pre-draft planning or a standalone worker.
// Take the lock inside an immediate transaction to serialize with settings.
func (s *Store) BeginWorkModeActivity(ctx context.Context, projectID string) (func(), error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	f, err := openWorkModeLock(ctx, tx, projectID, true)
	if err != nil {
		return nil, err
	}
	// Activities can coexist. Only the brief settings probe takes LOCK_EX.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// The kernel releases the reservation when the descriptor closes or the
// process exits. Never unlink the file while another handle may use it.
func openWorkModeLock(ctx context.Context, db workModeReader, projectID string, create bool) (*os.File, error) {
	var path string
	if err := db.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("%w: work mode requires a file-backed database", model.ErrUnavailable)
	}
	path += fmt.Sprintf(".work-mode-%x.lock", sha256.Sum256([]byte(projectID)))
	flags := syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if create {
		flags |= syscall.O_CREAT
	}
	fd, err := syscall.Open(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		_ = f.Close()
		return nil, model.ErrUnauthorized
	}
	return f, nil
}
