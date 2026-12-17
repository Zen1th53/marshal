package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// deliveryBranch is the branch run delivers to: the project's branch, or,
// for a default-edition Manual order, the branch the owner's checkout was on
// when he gave it (bound in the run's TargetRef when the order was saved).
// A plain order follows the owner's checkout the way his own git work does;
// Auto and the governed edition keep the project's branch.
func deliveryBranch(run marshal.Run, project model.Project) string {
	if standaloneManualRun(run) {
		if branch, ok := strings.CutPrefix(run.TargetRef, "refs/heads/"); ok && branch != "" {
			return branch
		}
	}
	return project.DefaultBranch
}

// checkedOutBranch is the branch the owner's checkout is on, or "" when it
// is on no branch (a detached HEAD) or on one of MARSHAL's own branches.
func (s *MarshalService) checkedOutBranch(ctx context.Context) string {
	ref, err := gitMarshal(ctx, s.Repository, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/")
	if !ok || branch == "" || strings.HasPrefix(branch, statepath.RefName+"/") {
		return ""
	}
	return branch
}

// orderDeliveryBranch is the branch a run about to be approved delivers to.
// A default-edition Manual order takes the branch the owner is on now, so
// the commit it starts from (HEAD) and the branch it lands on agree; with no
// branch checked out it falls back to the project's branch, and the merge
// reply names where the work went.
func (s *MarshalService) orderDeliveryBranch(ctx context.Context, run marshal.Run, project model.Project) string {
	if !standaloneManualRun(run) {
		return project.DefaultBranch
	}
	if run.TargetRef != "" {
		return deliveryBranch(run, project)
	}
	if branch := s.checkedOutBranch(ctx); branch != "" {
		return branch
	}
	return project.DefaultBranch
}

// manualDeliveredSomewhere is manualDeliveredWhere when no branch is known.
const manualDeliveredSomewhere = "The work is delivered"

// manualDeliveredWhere says where a delivered Manual run's work is: on the
// owner's branch by name, and, when his checkout is somewhere else now, that
// the checkout does not have it. It never says "your branch" for a branch
// the owner is not on.
func (s *MarshalService) manualDeliveredWhere(ctx context.Context, run marshal.Run) string {
	project, err := s.Store.Project(ctx)
	if err != nil {
		return manualDeliveredSomewhere
	}
	branch := deliveryBranch(run, project)
	switch now := s.checkedOutBranch(ctx); {
	case branch == "":
		return manualDeliveredSomewhere
	case now == branch:
		return fmt.Sprintf("The work is on your branch %s", branch)
	case now == "":
		return fmt.Sprintf("The work is on the branch %s; your checkout is on no branch now, so it does not show it", branch)
	default:
		return fmt.Sprintf("The work is on the branch %s, where the order was given; your checkout is on %s now, which does not have it", branch, now)
	}
}

// manualOtherTasksOpen reports whether the run still has a task, besides
// taskID, that is neither merged nor cancelled. A Manual run reaches the
// owner's branch only when its last task is merged (or on /marshal close);
// until then a merge lands on the run's integration branch.
func manualOtherTasksOpen(run marshal.Run, taskID string) bool {
	for _, t := range run.Tasks {
		if t.PlanTaskID != taskID && t.State != marshal.Merged && t.State != marshal.Cancelled {
			return true
		}
	}
	return false
}

const ManualMergeAction = "merge it to put it on your branch"

// manualMergeEffect names the action and says when a multi-task run delivers.
func manualMergeEffect(run marshal.Run, taskID string) string {
	if manualOtherTasksOpen(run, taskID) {
		return ManualMergeAction + " (the integration branch is delivered after the last task is merged)"
	}
	return ManualMergeAction
}

// manualIntegratedWhere is the clause after "is merged into the run;" for a
// merge that did not deliver: where the work goes next and when.
func (s *MarshalService) manualIntegratedWhere(ctx context.Context, run marshal.Run) string {
	target := "your branch"
	if project, err := s.Store.Project(ctx); err == nil {
		if branch := deliveryBranch(run, project); branch != "" {
			target = branch
		}
	}
	return "it reaches " + target + " when the run's last task is merged."
}
