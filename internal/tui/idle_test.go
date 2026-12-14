package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestIdleScreenClockAndCursor(t *testing.T) {
	var out bytes.Buffer
	s := NewScreen(&Terminal{out: &out})
	now := time.Unix(100, 0).UTC()
	calls := 0
	s.clock = newHeaderClock(now, time.Second, func(now time.Time) string {
		calls++
		return now.Format("15:04:05")
	})
	lines := []string{"chat | " + s.clock.line, "body"}
	s.Render(lines, 40, 2, 2, 1)
	out.Reset()
	s.Render(lines, 40, 2, 2, 1)
	s.tickClock(now.Add(100 * time.Millisecond))
	if calls != 1 || out.Len() != 0 {
		t.Fatal("unchanged frame repainted")
	}
	s.Render(lines, 40, 2, 2, 2)
	if out.Len() == 0 {
		t.Fatal("cursor move lost")
	}
	out.Reset()
	s.tickClock(now.Add(time.Second))
	if calls != 2 || !strings.Contains(out.String(), "chat | 00:01:41") || strings.Contains(out.String(), "body") {
		t.Fatalf("unexpected clock diff %q", out.String())
	}
}
