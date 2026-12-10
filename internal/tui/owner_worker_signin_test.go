package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Build admission reads "not signed in" with the Board's own rule
// (v2MarshalIn.signedOut), so the two cannot disagree: agy's limits report
// asking for authentication makes agy signed out for both, unless a newer
// check found it signed in or a live Marshal session proves it.
func TestSignedOutRuleCoversTheQuotaReport(t *testing.T) {
	now := time.Now()
	report := usage.Quota{Provider: "agy", Reason: usage.ReasonNotSignedIn, ReadAt: now}
	input := func(q usage.Quota, check app.ProviderCheck) v2MarshalIn {
		return v2MarshalIn{
			Now:       now,
			Quotas:    map[string]usage.Quota{"agy": q},
			Checks:    map[string]app.ProviderCheck{"agy": check},
			SignedOut: map[string]string{},
			SignedIn:  map[string]bool{},
			Installed: map[string]bool{"agy": true},
		}
	}
	row := func(in v2MarshalIn) string {
		q, read := in.quota("agy")
		return in.providerWithLimit("agy", "gemini-4-neon-high", q, read, usage.Window{}, false).State
	}

	// The limits report asked for authentication; nothing newer says more.
	in := input(report, app.ProviderCheck{})
	reason, out := in.signedOut("agy", report, false)
	if !out || !strings.Contains(reason, "is not signed in") {
		t.Fatalf("agy with a limits report asking to sign in: signed out = %v (%q)", out, reason)
	}
	if got := row(in); got != "not signed in" {
		t.Fatalf("the Board row says %q where admission says signed out", got)
	}

	// A check after the report found agy signed in: the old report is over.
	old := report
	old.ReadAt = now.Add(-time.Minute)
	in = input(old, app.ProviderCheck{Auth: app.ProviderAuthObservation{Provider: "agy", Status: app.AuthStatusSignedIn, ObservedAt: now, Source: "test"}})
	if _, out := in.signedOut("agy", old, false); out {
		t.Fatal("agy is signed out on a report older than the check that found it signed in")
	}
	if got := row(in); got == "not signed in" {
		t.Fatal("the Board row says not signed in where admission says signed in")
	}

	// A report newer than the last successful check counts again.
	in = input(report, app.ProviderCheck{Auth: app.ProviderAuthObservation{Provider: "agy", Status: app.AuthStatusSignedIn, ObservedAt: now.Add(-time.Minute), Source: "test"}})
	if _, out := in.signedOut("agy", report, false); !out {
		t.Fatal("agy is signed in although its newer limits report asked to sign in")
	}

	// A reading with limits is no sign-out evidence.
	healthy := usage.Quota{Provider: "agy", Known: true, AsOf: now, ReadAt: now, Windows: []usage.Window{{Label: "Gemini wk", LeftPercent: 36, ResetsAt: now.Add(time.Hour)}}}
	in = input(healthy, app.ProviderCheck{})
	if _, out := in.signedOut("agy", healthy, false); out {
		t.Fatal("agy with a current limits reading is signed out")
	}

	// A failed sign-in this workspace saw counts; a live session proves a sign-in.
	in = input(usage.Quota{}, app.ProviderCheck{})
	in.SignedOut["agy"] = "agy is not signed in: sign in again"
	if reason, out := in.signedOut("agy", usage.Quota{}, false); !out || reason != "agy is not signed in: sign in again" {
		t.Fatalf("a sign-in failure seen here: signed out = %v (%q)", out, reason)
	}
	if _, out := in.signedOut("agy", usage.Quota{}, true); out {
		t.Fatal("agy is signed out although a live session runs on it")
	}
}

// A refused rebuild is shown with choices that work: the kept hand-in can
// be merged, and /marshal reassign, which a handed-in task refuses, is not
// offered, as a command answer or as a Manual stage refusal.
func TestRefusedRebuildIsShownWithoutReassign(t *testing.T) {
	refusal := &app.OwnerWorkerError{Task: "order-1", Provider: "agy", Reason: "has no limit left for gemini-4-neon-high", Choices: []string{"codex", "claude"}, Fixed: marshal.HandedIn}
	wrapped := fmt.Errorf("rebuild of order-1 did not start: %w\nThe earlier hand-in is intact. To merge it, type /marshal merge order-1", refusal)
	shown := manualPlainError(wrapped)
	if shown == nil {
		t.Fatal("the refusal was dropped")
	}
	for name, text := range map[string]string{
		"command":      plainCommandError("/marshal build order-1", wrapped),
		"manual stage": shown.Error(),
	} {
		for _, want := range []string{"You gave task order-1 to agy, and agy has no limit left for gemini-4-neon-high.", "MARSHAL did not move it.", "/marshal merge order-1", "codex and claude can run now"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s answer %q lacks %q", name, text, want)
			}
		}
		if strings.Contains(text, "/marshal reassign") {
			t.Fatalf("%s answer %q offers /marshal reassign for a handed-in task", name, text)
		}
	}
}
