package alignment

import (
	"context"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

// Guard is the central Core #2 Alignment Guard.
type Guard struct {
	diffInspector *DiffInspector
	blastAuditor  *BlastRadiusAuditor
}

func NewGuard() *Guard {
	return &Guard{
		diffInspector: NewDiffInspector(),
		blastAuditor:  NewBlastRadiusAuditor(),
	}
}

// EvaluateChanges checks proposed code changes against Goal contract invariants.
func (g *Guard) EvaluateChanges(
	ctx context.Context,
	goal model.GoalContract,
	taskGoalRevision int64,
	predictedFiles []string,
	observedFiles []string,
	deletedFiles []string,
	patchContent string,
	hasApprovalEvidence bool,
) (Result, error) {
	result := Result{
		Passed:          true,
		Violations:      make([]Violation, 0),
		PredictedFiles:  predictedFiles,
		ObservedFiles:   observedFiles,
		PredictedRadius: len(predictedFiles),
		ObservedRadius:  len(observedFiles),
		EvaluatedAt:     time.Now().UTC(),
	}

	// 1. Goal Version Drift Check
	if taskGoalRevision > 0 && taskGoalRevision < goal.Revision {
		result.Violations = append(result.Violations, Violation{
			Type:             CheckGoalDrift,
			Severity:         "BLOCKING",
			Message:          fmt.Sprintf("task executed against Goal revision %d; active Goal is revision %d", taskGoalRevision, goal.Revision),
			RequiresApproval: true,
		})
	}

	// 2. Blast Radius and Scope Lock Check
	blastViolations, err := g.blastAuditor.AuditBlastRadius(goal, predictedFiles, observedFiles, 3)
	if err != nil {
		return result, err
	}
	result.Violations = append(result.Violations, blastViolations...)

	// 3. Deletion-as-Satisfaction and Validation Removal Check
	diffViolations, err := g.diffInspector.InspectPatch(goal, deletedFiles, patchContent, hasApprovalEvidence)
	if err != nil {
		return result, err
	}
	result.Violations = append(result.Violations, diffViolations...)

	// Determine overall pass/fail status
	for _, v := range result.Violations {
		if v.Severity == "BLOCKING" {
			result.Passed = false
			break
		}
	}

	return result, nil
}
