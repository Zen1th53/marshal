//go:build !governed

package app

import (
	"testing"
	"time"
)

func TestExtremeVerificationTimeoutDefaultsTo30Minutes(t *testing.T) {
	if verificationTimeout != 30*time.Minute {
		t.Fatalf("verificationTimeout = %v, want 30m", verificationTimeout)
	}
}
