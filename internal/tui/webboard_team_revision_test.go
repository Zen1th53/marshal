package tui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The Architecture page's offer registers the revision Marshal writes from
// the code: it is offered against the accepted architecture, says exactly
// what happened, leaves a new use to the owner, and accepts nothing.
func TestGeneratedRevisionActionRegistersAndLeavesNewUsesToTheOwner(t *testing.T) {
	w, _ := teamWorkspace(t, "team-revision")
	orig := webTeamParts
	t.Cleanup(func() { webTeamParts = orig })
	var mu sync.Mutex
	revision, digest := int64(3), "digest-a"
	var asked []bool
	next := app.GeneratedRevision{Changed: true, NewUses: []archconform.PairSites{{Pair: archconform.Pair{From: "store", To: "api"},
		Sites: []archconform.Site{{File: "internal/store/s.go", Line: 3, Import: "example.com/shop/internal/api"}}}}}
	webTeamParts.accepted = func(context.Context, *Workspace) (int64, string) {
		mu.Lock()
		defer mu.Unlock()
		return revision, digest
	}
	webTeamParts.generate = func(_ context.Context, _ *Workspace, allowNew bool) (app.GeneratedRevision, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, allowNew)
		out := next
		if allowNew {
			out.NewUses, out.Allowed, out.Registered = nil, []archconform.Pair{{From: "store", To: "api"}}, true
			out.Contract = projectcontext.Contract{Revision: 4, RevisionReason: "Marshal wrote this revision from the code: 1 new dependency the owner allowed is added."}
		}
		return out, nil
	}

	c := mustTeamCapability(t, w, "team/architecture.sync", "architecture")
	if c.Revision != 3 || c.AttemptID != teamDigest("sync", "digest-a") || !slices.Equal(c.Values, []string{"review", "allow"}) {
		t.Fatalf("capability %+v", c)
	}
	// Without the owner's allow the new use is named and nothing is registered.
	a := runTestAction(t, w, c, "70112233445566778899aabbccddeeff", webboard.SettingPayload{Value: "review"})
	r := w.webTeamCommand(a)
	if r.Status != "done" || !strings.Contains(r.Text, "1 use(s) of another part that need your review (store → api (internal/store/s.go:3))") ||
		!strings.Contains(r.Text, "Allow them and review generated revision") || !strings.Contains(r.Text, "Nothing was registered.") {
		t.Fatalf("review: %+v", r)
	}
	assertNoArchitectureResultLink(t, r)
	if rec := teamReceipt(t, w, a); rec.Status != "applied" || !slices.Contains(rec.Effects, "architecture-revision-not-registered") {
		t.Fatalf("receipt %+v", rec)
	}
	// With it the revision waits for the owner's review; nothing is accepted.
	a = runTestAction(t, w, c, "71112233445566778899aabbccddeeff", webboard.SettingPayload{Value: "allow"})
	r = w.webTeamCommand(a)
	if r.Status != "done" || !strings.HasPrefix(r.Text, "Revision 4 waits for you. Marshal wrote this revision from the code: 1 new dependency the owner allowed is added. Open the architecture map to review it; Accept happens only there.") {
		t.Fatalf("allow: %+v", r)
	}
	if rec := teamReceipt(t, w, a); rec.Status != "applied" || !slices.Contains(rec.Effects, "architecture-revision-registered") {
		t.Fatalf("receipt %+v", rec)
	}
	if !slices.Equal(asked, []bool{false, true}) {
		t.Fatalf("asked %v", asked)
	}
	// A newer accepted revision is not the one the offer was made against.
	mu.Lock()
	revision, digest = 4, "digest-b"
	mu.Unlock()
	stale := runTestAction(t, w, c, "72112233445566778899aabbccddeeff", webboard.SettingPayload{Value: "review"})
	if r := w.webTeamCommand(stale); r.Status != "refused" || len(asked) != 2 {
		t.Fatalf("stale: %+v asked %v", r, asked)
	}
	// With nothing accepted there is nothing to revise.
	mu.Lock()
	revision, digest = 0, ""
	mu.Unlock()
	if _, ok := teamCapability(w, "team/architecture.sync", ""); ok {
		t.Fatal("a generated revision offered with nothing accepted")
	}
}

func TestGeneratedRevisionAnswers(t *testing.T) {
	for _, c := range []struct {
		name, want, effect string
		r                  app.GeneratedRevision
	}{
		{"unchanged", "The accepted architecture already says what the code does. Nothing was registered.", "architecture-revision-not-registered", app.GeneratedRevision{}},
		{"refused", "The revision written from the code would be refused: two parts claim src. Nothing was registered.", "architecture-revision-not-registered",
			app.GeneratedRevision{Changed: true, Problems: []string{"two parts claim src"}}},
		{"waiting", "Another architecture already waits for you: review it first. Nothing was registered.", "architecture-revision-not-registered", app.GeneratedRevision{Changed: true}},
	} {
		if text, effect := generatedRevisionAnswer(c.r); text != c.want || effect != c.effect {
			t.Errorf("%s: %q %q", c.name, text, effect)
		}
	}
	many := app.GeneratedRevision{Changed: true}
	for i := 0; i < generatedRevisionUsesShown+2; i++ {
		many.NewUses = append(many.NewUses, archconform.PairSites{Pair: archconform.Pair{From: "a", To: string(rune('b' + i))}})
	}
	if text, _ := generatedRevisionAnswer(many); !strings.Contains(text, "8 use(s)") || !strings.Contains(text, "a → g; and 2 more)") || !strings.Contains(text, "Allow them and review generated revision") {
		t.Fatalf("many: %s", text)
	}
}
