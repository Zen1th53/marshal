//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// mandatoryMemoryRefs is always empty here: this edition has no accepted
// project contract binding memory.
func (r *Runtime) mandatoryMemoryRefs(context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

// contractInventoryAffected is false: no project contract reads memory here.
func (r *Runtime) contractInventoryAffected(context.Context) bool { return false }

// contractMemoryStale is false: no project contract reads memory here.
func (r *Runtime) contractMemoryStale(context.Context) bool { return false }

func (r *Runtime) ownerMemoryApprovalRequest(_ context.Context, rec model.MemoryRecordV2) permission.Request {
	return MemoryPermissionRequest(rec)
}
