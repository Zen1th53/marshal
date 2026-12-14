//go:build governed

package app

import (
	"context"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func (*PlanService) bindRequiredPlanProjectContract(context.Context, *plan.ExecutionPlan) error {
	return nil
}

func (*Runtime) finalFixContract(context.Context, plan.ExecutionPlan) (projectcontext.Contract, error) {
	// The governed edition has no project contract store.
	return projectcontext.Contract{}, nil
}
