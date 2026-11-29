//go:build governed

package app

import (
	"context"
	"github.com/Zen1th53/marshal/internal/permission"
)

func (r *Runtime) bindPermissionProposalSource(_ context.Context, req permission.Request) (permission.Request, bool, error) {
	return req, false, nil
}
