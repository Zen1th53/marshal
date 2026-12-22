//go:build governed

package worker

import (
	"context"

	"github.com/Zen1th53/marshal/internal/workerterminal"
)

func heldLifelineContext(ctx context.Context, _ workerterminal.Lifecycle) (context.Context, bool) {
	return ctx, false
}
