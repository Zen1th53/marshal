package router

import (
	"context"
	"errors"
	"testing"
)

func TestT15A04AdversarialBoundaries(t *testing.T) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()

	// Excessive min context requirement
	_, err := rt.RankAdvanced(ctx, RouteRequest{RequiredCapabilities: []string{"code"}, MinContext: 2000000})
	if !errors.Is(err, ErrContextTooSmall) {
		t.Fatalf("expected ErrContextTooSmall, got %v", err)
	}
}
