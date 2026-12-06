package cli

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The terminal text says what the revision changes, lists each new use
// with its import sites as the owner's decision, and says what happened to
// the revision.
func TestArchitectureSyncText(t *testing.T) {
	r := app.GeneratedRevision{Contract: projectcontext.Contract{Revision: 4}, Changed: true, Status: archconform.Drifted, Failures: 1,
		Dropped: []archconform.Pair{{From: "api", To: "store"}}, Removed: []string{"fixtures"}, DroppedPaths: []string{"store: internal/store/rows.go"},
		Proposed: []archconform.ProposedPart{{ID: "jobs", Path: "jobs", Files: 2}}, Counts: []archconform.CountChange{{Part: "api", Was: 2, Now: 3}},
		NeedsReview: []string{`source anchor "internal/api/api.go#Serve": no such file`}, NewMemory: 1,
		NewUses: []archconform.PairSites{{Pair: archconform.Pair{From: "store", To: "api"}, Sites: []archconform.Site{{File: "internal/store/s.go", Line: 3, Import: "example.com/shop/internal/api"}}}}}
	text := architectureSyncText(r, true)
	for _, want := range []string{"Revision 4 of the architecture, written from the code with no model.", "Dependencies no import uses any more (dropped): 1\n  api → store",
		"Parts with no source left (removed): 1\n  fixtures", "Declared paths that match no file (dropped): 1", "Parts added for source no part owned: 1\n  jobs  jobs (2 files)",
		"api: 3 source files, was 2", "Sentences that need review: 1", "kept as context only: 1",
		"New uses the accepted architecture does not allow: 1. Marshal does not decide these.\n  store → api\n      internal/store/s.go:3 imports example.com/shop/internal/api",
		"--allow from:to, or return the change to the worker", "DRIFTED, 1 failed rule(s)", "Not registered: decide the new uses first."} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	r.NewUses, r.Allowed, r.Registered, r.Status, r.Failures = nil, []archconform.Pair{{From: "store", To: "api"}}, true, archconform.Verified, 0
	text = architectureSyncText(r, true)
	if !strings.Contains(text, "New dependencies you allowed: 1\n  store → api") || !strings.Contains(text, "Registered as the pending architecture") || strings.Contains(text, "Marshal does not decide") {
		t.Fatalf("allowed text:\n%s", text)
	}
	if text = architectureSyncText(app.GeneratedRevision{}, false); !strings.Contains(text, "already says what the code does") {
		t.Fatalf("unchanged text: %s", text)
	}
	// Only a new use: there is no revision until the owner decides it.
	only := app.GeneratedRevision{Status: archconform.Drifted, Failures: 1, NewUses: []archconform.PairSites{{Pair: archconform.Pair{From: "store", To: "api"},
		Sites: []archconform.Site{{File: "internal/store/s_windows.go", Line: 5, Import: "example.com/shop/internal/api", Constraint: "windows"}}}}}
	if text = architectureSyncText(only, false); !strings.Contains(text, "except for the new uses below") || strings.Contains(text, "Revision 0") || !strings.Contains(text, "store → api") ||
		!strings.Contains(text, "internal/store/s_windows.go:5 imports example.com/shop/internal/api (only in builds with windows)") {
		t.Fatalf("new use only:\n%s", text)
	}
	adopted := app.GeneratedRevision{Contract: projectcontext.Contract{Revision: 2}, Changed: true, Adopted: true, Status: archconform.Verified}
	if text = architectureSyncText(adopted, false); !strings.Contains(text, "was a legacy one: this revision holds it to the exact rules") {
		t.Fatalf("adoption:\n%s", text)
	}
}

func TestArchitectureSyncRefusesABadAllow(t *testing.T) {
	root := structureProject(t)
	_, stderr, code := runCLI(t, root, "architecture", "sync", "--allow", "store")
	if code == 0 || !strings.Contains(stderr, "write --allow as from:to") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}
