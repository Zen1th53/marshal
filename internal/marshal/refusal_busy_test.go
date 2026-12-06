package marshal

import (
	"slices"
	"testing"
)

// A busy refusal tells whoever reads it to wait, never to stop: the Marshal
// model reads the same next commands, and "/marshal stop" read as the next
// step for a plain follow-up order stopped work nobody asked to stop.
func TestBusyRefusalNeverSuggestsStop(t *testing.T) {
	r, ok := ParseRefusalSummary("a Marshal operation is already running: Manual build (kind=build, task=order-1)")
	if !ok || r.Code != RefusalCodeBusy {
		t.Fatalf("busy refusal not parsed: %+v %v", r, ok)
	}
	if slices.Contains(r.NextCommands, "/marshal stop") || !slices.Equal(r.NextCommands, []string{"/marshal status"}) {
		t.Fatalf("busy refusal next commands %v", r.NextCommands)
	}
}
