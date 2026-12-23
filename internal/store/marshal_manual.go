package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type ManualGoalBinding struct {
	ID        string `json:"goal_id"`
	Session   string `json:"-"`
	Revision  int64  `json:"goal_revision"`
	ProjectID string `json:"-"`
}

// ManualGoalRun finds the open run of this goal revision. For projects
// with older parallel runs, prefer the active plan for subsequent saves.
func (s *Store) ManualGoalRun(ctx context.Context, projectID string, goal ManualGoalBinding) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT r.run_id FROM marshal_runs r
		JOIN execution_plans p ON p.plan_id=json_extract(r.data_json, '$.PlanID')
			AND p.version=json_extract(r.data_json, '$.PlanVersion')
		LEFT JOIN execution_plan_active a ON a.plan_id=p.plan_id AND a.version=p.version
		WHERE r.project_id=? AND p.project_id=? AND p.goal_id=? AND p.goal_revision=?
			AND json_extract(r.data_json, '$.Settings.work_mode')=?
			AND json_extract(r.data_json, '$.State')<>? AND p.state<>'CANCELLED'
		ORDER BY a.plan_id IS NULL, r.rowid DESC LIMIT 1`,
		projectID, goal.ProjectID, goal.ID, goal.Revision, marshal.WorkModeManual, marshal.Closed).Scan(&id)
	return id, err
}

type ManualPlanNotes struct {
	Requirements string `json:"requirements"`
	Design       string `json:"design"`
}

func checkManualGoal(ctx context.Context, db workModeReader, projectID string, goal ManualGoalBinding) error {
	var mode marshal.WorkMode
	var current bool
	err := db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT json_extract(data_json, '$.work_mode') FROM marshal_settings WHERE project_id=$project), ''),
		EXISTS (SELECT 1 FROM (`+activeManualGoal+`) WHERE session_id=$session AND goal_id=$goal AND revision=$revision)`,
		sql.Named("project", projectID), sql.Named("canonical", goal.ProjectID), sql.Named("closed", marshal.Closed),
		sql.Named("session", goal.Session), sql.Named("goal", goal.ID), sql.Named("revision", goal.Revision)).Scan(&mode, &current)
	if err != nil {
		return err
	}
	if marshal.ProjectWorkMode(mode) != marshal.WorkModeManual {
		return marshal.ErrManualWorkModeUnavailable
	}
	if !current {
		return model.ErrGoalConflict
	}
	return nil
}

func (s *Store) CheckManualGoal(ctx context.Context, projectID string, goal ManualGoalBinding) error {
	return checkManualGoal(ctx, s.db, projectID, goal)
}

const manualPlanEvent = "marshal.manual.plan.saved"

func (s *Store) SaveManualPlanNotes(ctx context.Context, projectID string, goal ManualGoalBinding, event model.Event, actor string, notes ManualPlanNotes) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkManualGoal(ctx, tx, projectID, goal); err != nil {
		return err
	}
	event.Type, event.ProjectID, event.AggregateRevision = manualPlanEvent, projectID, goal.Revision
	event.Data = map[string]any{"goal_id": goal.ID, "session": goal.Session, "actor": actor, "notes": notes}
	if err = s.appendEventTx(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ManualPlanNotes(ctx context.Context, projectID string, goal ManualGoalBinding) (ManualPlanNotes, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(data_json, '$.notes') FROM audit_events
		WHERE event_type=? AND project_id=? AND json_extract(data_json, '$.session')=? AND aggregate_revision=?
		AND json_extract(data_json, '$.goal_id')=? ORDER BY rowid DESC LIMIT 1`,
		manualPlanEvent, projectID, goal.Session, goal.Revision, goal.ID).Scan(&raw)
	var notes ManualPlanNotes
	if errors.Is(err, sql.ErrNoRows) {
		return notes, nil
	}
	if err != nil {
		return notes, err
	}
	err = json.Unmarshal([]byte(raw), &notes)
	return notes, err
}

const activeManualGoal = `SELECT g.goal_id, g.revision, g.session_id FROM goal_active a
	JOIN goal_contracts g ON g.goal_id=a.active_goal_id AND g.revision=a.active_revision
	WHERE g.project_id=$canonical AND COALESCE(json_extract(g.intake_json, '$.confirmation'), '') <> 'CANCELLED'
	AND NOT EXISTS (
		SELECT 1 FROM execution_plans p JOIN marshal_runs r
		ON r.project_id=$project AND json_extract(r.data_json, '$.PlanID')=p.plan_id
		AND json_extract(r.data_json, '$.PlanVersion')=p.version
		WHERE p.project_id=g.project_id AND p.goal_id=g.goal_id AND p.goal_revision=g.revision
		AND json_extract(r.data_json, '$.State')=$closed
	)`

func (s *Store) ActiveManualGoal(ctx context.Context, projectID, canonicalID string) (model.GoalContract, error) {
	var id string
	var revision int64
	err := s.db.QueryRowContext(ctx, `SELECT goal_id,revision FROM (`+activeManualGoal+`)`, sql.Named("project", projectID),
		sql.Named("canonical", canonicalID), sql.Named("closed", marshal.Closed)).Scan(&id, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		err = model.ErrGoalNotFound
	}
	if err != nil {
		return model.GoalContract{}, err
	}
	return s.GetGoalContract(ctx, id, revision)
}

type goalWorkModeProjectKey struct{}

// WithGoalWorkModeProject supplies the data-project identity for an owner
// goal creation. The store resolves the current mode in its write transaction.
func WithGoalWorkModeProject(ctx context.Context, projectID string) context.Context {
	return context.WithValue(ctx, goalWorkModeProjectKey{}, projectID)
}

func checkManualGoalAdmission(ctx context.Context, tx *sql.Tx, canonicalID string) (bool, error) {
	projectID, ok := ctx.Value(goalWorkModeProjectKey{}).(string)
	if !ok {
		return false, nil
	}
	var mode marshal.WorkMode
	err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT json_extract(data_json, '$.work_mode') FROM marshal_settings WHERE project_id=?), '')`, projectID).Scan(&mode)
	if err != nil || marshal.ProjectWorkMode(mode) != marshal.WorkModeManual {
		return false, err
	}
	var id string
	var revision int64
	err = tx.QueryRowContext(ctx, `SELECT goal_id,revision FROM (`+activeManualGoal+`)`, sql.Named("project", projectID),
		sql.Named("canonical", canonicalID), sql.Named("closed", marshal.Closed)).Scan(&id, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err == nil {
		return false, model.ErrGoalConflict
	}
	return false, err
}

func checkManualApprovedPlan(ctx context.Context, tx *sql.Tx, projectID string, run marshal.Run) error {
	var goal ManualGoalBinding
	err := tx.QueryRowContext(ctx, `SELECT g.goal_id,g.session_id,g.revision,g.project_id
		FROM execution_plan_active a JOIN execution_plans p ON p.project_id=a.project_id
			AND p.plan_id=a.plan_id AND p.version=a.version
		JOIN goal_contracts g ON g.goal_id=p.goal_id AND g.revision=p.goal_revision AND g.project_id=p.project_id
		WHERE a.plan_id=? AND a.version=? AND p.state='APPROVED'`, run.PlanID, run.PlanVersion).
		Scan(&goal.ID, &goal.Session, &goal.Revision, &goal.ProjectID)
	if err != nil {
		return err
	}
	return checkManualGoal(ctx, tx, projectID, goal)
}
