package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/usage"
)

type limitReadingsKey struct{}

// WithLimitReadings hands the last limit readings to a choice of a role's
// model. A window attached to the project's host has them from the host; its own
// runtime reads none.
func WithLimitReadings(ctx context.Context, quotas []usage.Quota) context.Context {
	return context.WithValue(ctx, limitReadingsKey{}, quotas)
}

func (r *Runtime) limitReadings(ctx context.Context) []usage.Quota {
	if polling := r.pollingService.Load(); polling != nil {
		return polling.Quotas()
	}
	quotas, _ := ctx.Value(limitReadingsKey{}).([]usage.Quota)
	return quotas
}
