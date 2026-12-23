//go:build linux

package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/model"
)

func acceptanceGoal(ws *Workspace) model.GoalContract {
	now := time.Now().UTC()
	return model.GoalContract{ID: "GOAL-acceptance", SessionID: ws.sessionID, ProjectID: ws.projectID,
		OriginalRequest: "exercise the acceptance lifecycle", RequestDigest: "sha256:acceptance-goal-v1",
		ConstitutionVersion: constitution.Current.String(), Confirmation: model.ConfirmationPending, Revision: 1,
		DesiredOutcome: "Exercise durable Community TUI acceptance paths", Risk: model.R1,
		AuthoritySource: "acceptance fixture", UnderstandingState: model.GoalReady, CreatedAt: now, UpdatedAt: now}
}
