package tui

import (
	"testing"
	"time"
)

// Activity mixed UTC and local times ("01:31 · plan approved" next to
// "06:31 · note"): events stored in UTC were printed as stored. Every
// Board time is shown in local time.
func TestBoardClockIsLocalTime(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("UTC+5", 5*3600)
	t.Cleanup(func() { time.Local = old })
	at := time.Date(2026, 12, 6, 1, 31, 0, 0, time.UTC)
	if got := clock(at); got != "06:31" {
		t.Fatalf("clock(%v) = %q, want local 06:31", at, got)
	}
}
