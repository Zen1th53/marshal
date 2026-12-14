package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

// ArchitectureStatus is what the workspace shows about the browser
// architecture review. It reads the review's own state; it grants nothing.
type ArchitectureStatus struct {
	Exists   bool
	Revision int64
	Accepted bool
	// OwnerAccepted is set when the owner accepted the review in the
	// browser but the project contract it was built from is not active yet
	// (Accepted is false): the owner's part is done, the runtime or the
	// Marshal's allow has yet to apply it.
	OwnerAccepted bool
	Answering     bool // the Marshal is answering a request
	Open          int  // unresolved requests waiting for the owner
	Requests      int  // every unresolved request: Open plus those the Marshal is answering
	// ContractRevision is the project contract revision the review shows
	// (the revision the owner accepts), 0 when the review names none.
	// Revision is the review page's own counter and can differ from it.
	ContractRevision int64
	// Withdrawn is set when the review shows a proposal that is neither
	// accepted, accepted by the owner, nor waiting any more: it was
	// withdrawn (for example when the owner closed the run that waited for
	// it), so there is nothing to accept on it.
	Withdrawn bool
	// WithdrawnNote says why, in the words the review page shows.
	WithdrawnNote string
}

// ProposedRevision is the contract revision the review proposes, falling
// back to the review's own revision when it names no contract.
func (s ArchitectureStatus) ProposedRevision() int64 {
	if s.ContractRevision > 0 {
		return s.ContractRevision
	}
	return s.Revision
}

// ArchitectureReviewStatus reads the browser review's own state for the TUI
// status line: whether a review exists, its revision, whether it is
// accepted, whether the Marshal is answering a request, and how many
// requests wait for the owner. It reads only the owner runtime's own review
// and grants nothing.
func (r *Runtime) ArchitectureReviewStatus(ctx context.Context) (ArchitectureStatus, error) {
	if err := ctx.Err(); err != nil {
		return ArchitectureStatus{}, err
	}
	if r == nil || r.layout.RuntimeDir != filepath.Join(r.layout.Root, statepath.DirName) {
		return ArchitectureStatus{}, model.ErrPolicyDenied
	}
	revision, digest := r.AcceptedArchitecture(ctx)
	var accepted ArchitectureStatus
	if digest != "" {
		accepted = ArchitectureStatus{Exists: true, Revision: revision, Accepted: true}
	}
	directory := r.architectureStatusDirectory()
	manual, err := r.ManualWorkMode(ctx)
	if err != nil {
		return ArchitectureStatus{}, err
	}
	if manual {
		goal, err := r.ManualGoal(ctx)
		if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
			return ArchitectureStatus{}, err
		}
		if goal.ID != "" {
			directory = filepath.Join(directory, manualArchitectureKey(manualGoalBinding(goal)))
		}
	}
	status, _, err := r.readArchitectureStatus(ctx, directory)
	if err != nil {
		return ArchitectureStatus{}, err
	}
	if !status.Exists {
		return accepted, nil
	}
	if status.Accepted && accepted.Exists {
		// A comment on the accepted page keeps it accepted; the Board still
		// counts it as an open request until the Marshal answers it.
		accepted.Answering, accepted.Open, accepted.Requests = status.Answering, status.Open, status.Requests
		return accepted, nil
	}
	return status, nil
}

func (r *Runtime) architectureStatusDirectory() string {
	return filepath.Join(r.layout.RuntimeDir, "architecture", "review")
}

func (r *Runtime) readArchitectureStatus(ctx context.Context, directory string) (ArchitectureStatus, string, error) {
	data, err := readArchitecturePrivateFile(directory, "state.json", architectureContextLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return ArchitectureStatus{}, "", nil
	}
	if err != nil {
		return ArchitectureStatus{}, "", err
	}
	packet, err := architecturereview.ValidateStoredState(data, r.ProjectIdentity())
	if err != nil {
		return ArchitectureStatus{}, "", err
	}
	var bound struct {
		Status   string `json:"status"`
		Revision int64  `json:"revision"`
	}
	if err := json.Unmarshal(packet, &bound); err != nil {
		return ArchitectureStatus{}, "", err
	}
	var raw struct {
		Comments []struct {
			Status   string `json:"status"`
			Resolved bool   `json:"resolved"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return ArchitectureStatus{}, "", err
	}
	status := ArchitectureStatus{Exists: true, Revision: bound.Revision, Accepted: bound.Status == "accepted"}
	// A review built from a project contract is accepted only when that
	// contract is: the Board and the Marshal read the same acceptance.
	if err := r.bindArchitectureAcceptance(ctx, data, &status); err != nil {
		return ArchitectureStatus{}, "", err
	}
	for _, c := range raw.Comments {
		if c.Resolved {
			continue
		}
		status.Requests++
		if c.Status == "queued" || c.Status == "running" {
			status.Answering = true
			continue
		}
		status.Open++
	}
	return status, fmt.Sprintf("saved:%x", sha256.Sum256(packet)), nil
}

// acceptedSavedArchitecture finds a validated acceptance in the active Manual
// goal, the latest run's exact goal revision, or the project-level review.
func (r *Runtime) acceptedSavedArchitecture(ctx context.Context) (ArchitectureStatus, string, *store.ManualGoalBinding) {
	if r == nil || r.store == nil || r.layout.RuntimeDir != filepath.Join(r.layout.Root, statepath.DirName) {
		return ArchitectureStatus{}, "", nil
	}
	directory := r.architectureStatusDirectory()
	var goals []store.ManualGoalBinding
	if active, err := r.ManualGoal(ctx); err == nil {
		goals = append(goals, manualGoalBinding(active))
	}
	if _, row, err := r.store.LatestMarshalRun(ctx, r.ProjectID()); err == nil && row.Value.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		if plan, err := r.store.GetPlan(ctx, row.Value.PlanID, row.Value.PlanVersion); err == nil && plan.Goal.ProjectID == r.ProjectIdentity() {
			goals = append(goals, store.ManualGoalBinding{ID: plan.Goal.GoalID, Revision: plan.Goal.Revision})
		}
	}
	for _, goal := range goals {
		if status, digest, err := r.readArchitectureStatus(ctx, filepath.Join(directory, manualArchitectureKey(goal))); err == nil && status.Accepted {
			return status, digest, &goal
		}
	}
	if status, digest, err := r.readArchitectureStatus(ctx, directory); err == nil && status.Accepted {
		return status, digest, nil
	}
	return ArchitectureStatus{}, "", nil
}

func (r *Runtime) startAcceptedSavedArchitecture(ctx context.Context, want string, hooks ArchitectureReviewHooks) (*ArchitectureReviewSession, error) {
	_, digest, goal := r.acceptedSavedArchitecture(ctx)
	if digest == "" {
		return nil, model.ErrNotFound
	}
	if want != "" && want != digest {
		return nil, model.ErrConflict
	}
	hooks.inspectSaved, hooks.manualGoal = digest, goal
	return r.startArchitectureReview(ctx, &MarshalCLI{runtime: r}, "", hooks)
}
