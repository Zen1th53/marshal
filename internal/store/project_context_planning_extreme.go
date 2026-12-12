//go:build !governed

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Planning inspection is data only. Audience contains independently authorized
// canonical scopes; neither this API nor Planning mode creates owner grants.
type ProjectPlanningContextRequest struct {
	Binding  projectcontext.Binding
	Audience ProjectContextAudience
	Prefix   string
	ByteCap  int
	Now      time.Time
}

type ProjectPlanningContextSnapshot struct {
	Snapshot  ProjectContextSnapshot
	Goal      model.GoalContract
	Selection projectcontext.Selection
	Binding   projectcontext.Binding
	Packet    projectcontext.Packet
}

// ReadNativePlanningIntake observes the active goal and accepted architecture
// together, including the cases where one or both are still pending.
func (s *Store) ReadNativePlanningIntake(ctx context.Context, session string, project projectcontext.ProjectBinding) (model.GoalContract, AcceptedProjectContract, error) {
	var goal model.GoalContract
	var accepted AcceptedProjectContract
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return goal, accepted, err
	}
	defer tx.Rollback()
	goal, err = readActiveGoalContract(ctx, tx, session)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return goal, accepted, err
	}
	c, version, digest, err := readProjectContract(ctx, tx, project)
	if err != nil && !errors.Is(err, projectcontext.ErrReviewPending) {
		return goal, accepted, err
	}
	return goal, AcceptedProjectContract{Contract: c, Version: version, Digest: digest}, tx.Commit()
}

// ReadProjectPlanningContext observes one CURRENT accepted contract and exact
// active session Goal in one short read-only transaction. Every mandatory ref,
// including future task/component/path-only policy, is read with its exact ACL
// before its body and rendered in full or refused. No receipt, event, acceptance,
// promotion, Recall ranking, network/model effect or authority is produced.
func (s *Store) ReadProjectPlanningContext(ctx context.Context, request ProjectPlanningContextRequest) (ProjectPlanningContextSnapshot, error) {
	return s.readProjectGoalContext(ctx, request, false)
}

// ReadProjectCompletionContext renders the same full context against the
// active approved plan's immutable Goal revision.
func (s *Store) ReadProjectCompletionContext(ctx context.Context, request ProjectPlanningContextRequest) (ProjectPlanningContextSnapshot, error) {
	return s.readProjectGoalContext(ctx, request, true)
}

func (s *Store) readProjectGoalContext(ctx context.Context, request ProjectPlanningContextRequest, completion bool) (ProjectPlanningContextSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ProjectPlanningContextSnapshot{}, err
	}
	defer tx.Rollback()
	view, err := readProjectGoalContext(ctx, tx, request, completion)
	if err != nil {
		return ProjectPlanningContextSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return ProjectPlanningContextSnapshot{}, err
	}
	return view, nil
}

func readProjectPlanningContext(ctx context.Context, tx *sql.Tx, request ProjectPlanningContextRequest) (ProjectPlanningContextSnapshot, error) {
	return readProjectGoalContext(ctx, tx, request, false)
}

func readProjectGoalContext(ctx context.Context, tx *sql.Tx, request ProjectPlanningContextRequest, completion bool) (ProjectPlanningContextSnapshot, error) {
	var zero ProjectPlanningContextSnapshot
	b := request.Binding
	if request.ByteCap < 1 || request.ByteCap > projectcontext.MaximumPacketBytes {
		return zero, projectcontext.ErrBudget
	}
	if request.Now.IsZero() || b.FormatVersion != projectcontext.FormatVersion || b.Project.CanonicalID == "" || b.Project.StorageID == "" || b.Principal == "" || b.Principal != request.Audience.Actor || b.Session == "" || b.GoalID == "" || b.GoalRevision < 1 || b.TaskID != "" || b.CanonicalTaskID != "" {
		return zero, projectcontext.ErrInvalid
	}
	c, _, digest, err := readProjectContract(ctx, tx, b.Project)
	if b.Contract != (projectcontext.ContractRef{}) && errors.Is(err, projectcontext.ErrReviewPending) {
		return zero, projectcontext.ChangedBecause("project_context_planning_extreme.go:57", "the accepted architecture is no longer available")
	}
	if err != nil {
		return zero, err
	}
	current := projectcontext.ContractRef{ID: c.ID, Revision: c.Revision, Digest: digest}
	if b.Contract != (projectcontext.ContractRef{}) && b.Contract != current {
		return zero, projectcontext.ChangedBecause("project_context_planning_extreme.go:57", "the accepted architecture revision changed")
	}
	if completion {
		if err := validateProjectContextPlan(ctx, tx, b); err != nil {
			return zero, err
		}
	}
	goal, err := readProjectContextGoal(ctx, tx, b, completion)
	if err != nil {
		return zero, err
	}
	selection, err := projectcontext.PlanningSelection(c)
	if err != nil {
		return zero, err
	}
	snapshot, err := readProjectContextSnapshot(ctx, tx, b.Project, request.Audience, selection, request.Now)
	if err != nil {
		return zero, err
	}
	if snapshot.CurrentContract != current {
		return zero, projectcontext.ChangedBecause("project_context_planning_extreme.go:80", "the accepted architecture changed while its required memories were being read")
	}
	b.Contract = current
	b.RequiredStateDigest = snapshot.StateDigest
	b.InventoryDigest = snapshot.InventoryDigest
	b.ManifestDigest = ""
	packet, err := projectcontext.RenderWithPrefix(projectcontext.Manifest{Contract: snapshot.Contract, Goal: projectcontext.GoalFromCanonical(goal), Binding: b, Selection: selection, Records: snapshot.Records}, request.Prefix, request.ByteCap)
	if err != nil {
		return zero, err
	}
	b.ManifestDigest = packet.ManifestDigest
	return ProjectPlanningContextSnapshot{Snapshot: snapshot, Goal: goal, Selection: selection, Binding: b, Packet: packet}, nil
}
