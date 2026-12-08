package ratelimit

import "testing"

func TestRateLimiterTokenBucketAndPrincipalIsolation(t *testing.T) {
	rl := NewRateLimiter(10, 2) // 10 rps, burst 2

	// Principal A consumes burst (2 requests)
	if ok, _ := rl.Allow("principal-a"); !ok {
		t.Fatal("expected 1st request for principal-a to be allowed")
	}
	if ok, _ := rl.Allow("principal-a"); !ok {
		t.Fatal("expected 2nd request for principal-a to be allowed")
	}
	// 3rd immediate request for principal-a should be rejected
	if ok, retryAfter := rl.Allow("principal-a"); ok {
		t.Fatal("expected 3rd request for principal-a to be rejected")
	} else if retryAfter <= 0 {
		t.Fatalf("expected positive retryAfter, got %v", retryAfter)
	}

	// Principal B should NOT be affected by principal A exhaustion (isolation)
	if ok, _ := rl.Allow("principal-b"); !ok {
		t.Fatal("expected principal-b to be allowed independently")
	}
}
