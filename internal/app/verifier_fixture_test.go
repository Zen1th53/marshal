package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// fixtureVerifierProvider is the final-check provider of a test that drives
// the real verification path through fake provider binaries: the runtime's
// own pick when a provider can check, else label (the governed edition,
// where no provider is installed and the fixture's checks are injected).
func fixtureVerifierProvider(rt *Runtime, label string) func(context.Context, marshal.Run) (string, error) {
	return func(_ context.Context, run marshal.Run) (string, error) {
		if p, err := rt.independentVerifierProvider(run); err == nil {
			return p, nil
		}
		return label, nil
	}
}
