//go:build !governed

package worker

import (
	"context"
	"runtime"

	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// heldLifelineContext asks for a held start, where this system has one.
func heldLifelineContext(ctx context.Context, observe workerterminal.Lifecycle) (context.Context, bool) {
	return workerterminal.WithHeldLifecycle(ctx, observe), runtime.GOOS == "linux"
}
