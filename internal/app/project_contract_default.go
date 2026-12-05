//go:build governed

package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// OperatorInstructionBinding names the exact artifact a recorded owner
// instruction authorizes: the pending project contract draft the owner's
// browser Accept stands for.
type OperatorInstructionBinding struct {
	Kind, Ref, ID string
	Revision      int64
	Digest        string
}

func privateProjectContractKind(permission.Request) bool { return false }
func (r *Runtime) commitBrokerProjectContractPermission(context.Context, permission.Request, bool, model.Event) (bool, error) {
	return false, nil
}

// Community has no model acceptance: the owner's browser click is required.
func (r *Runtime) RecordProjectContractOperatorInstruction(context.Context, string, string, string, string, time.Time) (OperatorInstructionBinding, bool, error) {
	return OperatorInstructionBinding{}, false, model.ErrPolicyDenied
}

// Community has no project contract to reconcile.
func (r *Runtime) ReconcileOwnerAcceptedProjectContract(context.Context) (bool, error) {
	return false, nil
}

// ApplyOwnerAcceptedProjectContract has no project-contract store to apply
// in this edition.
func (r *Runtime) ApplyOwnerAcceptedProjectContract(context.Context) (bool, error) {
	return false, nil
}
