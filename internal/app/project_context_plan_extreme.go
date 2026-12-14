//go:build !governed

package app

import (
	"context"
	"errors"
	"reflect"

	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func (s *PlanService) bindRequiredPlanProjectContract(ctx context.Context, p *plan.ExecutionPlan) error {
	accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		// An uninitialized project may retain a planning draft, which conveys
		// no execution authority. Actual required-context effects refuse nil.
		return nil
	}
	if err != nil {
		return err
	}
	if string(p.ProjectID) != s.runtime.ProjectIdentity() {
		return projectcontext.Changed("project_context_plan_extreme.go:25")
	}
	ref := projectcontext.ContractRef{ID: accepted.Contract.ID, Revision: accepted.Contract.Revision, Digest: accepted.Digest}
	p.RequiredProjectContract = &ref
	return nil
}

// validateDeliveryContract keeps the Process 04 scope immutable. Auto can
// bind the exact accepted revision in its delivery proof.
func validateDeliveryContract(p plan.ExecutionPlan, ref projectcontext.ContractRef) error {
	if p.DefersArchitecture() {
		return nil
	}
	if pinned, err := requiredApprovedPlanProjectContract(p); err != nil || pinned != ref {
		return projectcontext.Changed("approved project contract")
	}
	return nil
}

// Worker admission for a pinned plan uses its original contract so the store
// can compare the task's applicable scope across accepted revisions.
func workerProjectContractRef(p plan.ExecutionPlan, current projectcontext.ContractRef) (projectcontext.ContractRef, error) {
	if p.DefersArchitecture() {
		return current, nil
	}
	return requiredApprovedPlanProjectContract(p)
}

func requiredApprovedPlanProjectContract(p plan.ExecutionPlan) (projectcontext.ContractRef, error) {
	if p.RequiredProjectContract == nil {
		return projectcontext.ContractRef{}, projectcontext.ErrReviewPending
	}
	if p.ApprovedScope == nil || !reflect.DeepEqual(p.RequiredProjectContract, p.ApprovedScope.RequiredProjectContract) || p.ApprovalScopeDigest != p.ApprovedScope.Digest() {
		return projectcontext.ContractRef{}, projectcontext.Changed("project_context_plan_extreme.go:37")
	}
	return *p.RequiredProjectContract, nil
}

func (r *Runtime) finalFixContract(ctx context.Context, p plan.ExecutionPlan) (projectcontext.Contract, error) {
	if r == nil || r.store == nil {
		return projectcontext.Contract{}, nil
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) && p.RequiredProjectContract == nil {
		return projectcontext.Contract{}, nil
	}
	if err != nil {
		return projectcontext.Contract{}, err
	}
	c := accepted.Contract
	if ref := p.RequiredProjectContract; ref != nil && (ref.ID != c.ID || ref.Revision != c.Revision || ref.Digest != accepted.Digest) {
		return projectcontext.Contract{}, projectcontext.Changed("final fix architecture")
	}
	return c, nil
}
