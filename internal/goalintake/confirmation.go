package goalintake

import (
	"fmt"
	"sort"

	"github.com/Zen1th53/marshal/internal/model"
)

// This file decides who confirms a Goal.
//
// ULTRA can delegate ordinary confirmation. The question this file answers is
// which confirmations are ordinary, and the answer is deliberately narrow:
// delegation exists so a user is not asked about routine work forty times an
// hour, not so that the dangerous cases stop being asked about. A delegation
// rule that covered the dangerous cases would be indistinguishable from having
// no confirmation at all.

// hardApprovalDimensions are the dimensions no delegation may cover.
//
// These are the effects a person would want to have been asked about even if
// they had switched every convenience on: work that cannot be undone, work
// that reaches outside the project, work touching sensitive data, work
// requiring privilege, and work on something people depend on.
var hardApprovalDimensions = map[string]Level{
	"reversibility":           LevelHigh,
	"external_effects":        LevelHigh,
	"data_sensitivity":        LevelHigh,
	"privilege":               LevelHigh,
	"operational_criticality": LevelHigh,
}

// RequiresHardApproval reports whether an assessment reaches a level that a
// person must approve regardless of mode or policy.
func RequiresHardApproval(assessment Assessment) ([]string, bool) {
	dimensions := assessment.Dimensions()
	var triggered []string
	for name, threshold := range hardApprovalDimensions {
		if dimensions[name].AtLeast(threshold) {
			triggered = append(triggered, name)
		}
	}
	sort.Strings(triggered)
	return triggered, len(triggered) > 0
}

// ApproveContract applies the Process 03 user-confirmation rule to a durable
// GoalContract. Persistence and CAS remain the application service's job; this
// function is the lifecycle authority for whether the transition is valid.
func ApproveContract(goal model.GoalContract) (model.GoalContract, error) {
	if len(goal.UnresolvedDecisions) > 0 || goal.UnderstandingState == model.GoalNeedsInput {
		return goal, fmt.Errorf("%w: a goal with unresolved decisions cannot be approved", ErrInvalidIntake)
	}
	if goal.Confirmation == model.ConfirmationCancelled {
		return goal, fmt.Errorf("%w: a cancelled goal cannot be approved", ErrInvalidIntake)
	}
	approved := goal
	approved.Confirmation = model.ConfirmationApproved
	return approved, nil
}
