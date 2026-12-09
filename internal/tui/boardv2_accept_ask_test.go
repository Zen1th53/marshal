package tui

import "testing"

// The owner's pending Accept names the revision the review shows.
func TestFromYouNamesTheArchitectureRevision(t *testing.T) {
	in := flowIn{archPending: true, archRev: 3}
	if got, ok := fromYou(in); got != "Accept the architecture (rev 3)" || ok {
		t.Fatalf("fromYou = %q %v", got, ok)
	}
	in.archRev = 0
	if got, _ := fromYou(in); got != "Accept the architecture" {
		t.Fatalf("revision unknown: %q", got)
	}
}
