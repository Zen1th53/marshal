package tui

import (
	"strings"
	"testing"
)

// An Antigravity Marshal refused the owner's first order, saying the marshal
// tools were not attached, because agy's own documentation names only
// global and plugin MCP files. Its hidden instructions now say the tools
// are attached and load lazily; other providers are unchanged.
func TestAntigravityMarshalIsToldItsToolsAreAttached(t *testing.T) {
	got := withProviderToolsNote("antigravity", "brief")
	if !strings.Contains(got, "marshal_proposal_submit") || !strings.Contains(got, "load lazily") {
		t.Fatalf("agy instructions lack the tools note: %q", got)
	}
	if again := withProviderToolsNote("antigravity", got); again != got {
		t.Fatal("the note was added twice")
	}
	for _, p := range []string{"claude", "codex", "opencode"} {
		if withProviderToolsNote(p, "brief") != "brief" {
			t.Fatalf("%s instructions changed", p)
		}
	}
}
