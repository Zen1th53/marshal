package router

import (
	"context"
	"testing"
)

func BenchmarkRoute(b *testing.B) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()
	caps := []string{"code", "refactor"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = rt.RankAdvanced(ctx, RouteRequest{RequiredCapabilities: caps, MinContext: 32000})
	}
}
