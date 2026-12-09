package usage

import (
	"path/filepath"
	"strings"
	"testing"
)

// The Codex account is named by its home's label: never an absolute path and
// never a full e-mail, also for a start CODEX_HOME outside the user's home
// and for a home named after its account. A home is found by that label
// only; a path is not a label.
func TestCodexHomeLabelNeverPathOrEmail(t *testing.T) {
	userHome := t.TempDir()
	outside := filepath.Join(t.TempDir(), "work-account")
	five := filepath.Join(userHome, ".codex-5")
	named := filepath.Join(userHome, ".codex-dev.user@example.com")
	writeCodexAuthAs(t, outside, "owner@example.com", "user-0", "acct-0")
	writeCodexAuthAs(t, five, "five@example.com", "user-5", "acct-5")
	writeCodexAuthAs(t, named, "dev.user@example.com", "user-d", "acct-d")

	homes := CodexHomes(userHome, outside)
	if len(homes) != 3 {
		t.Fatalf("homes = %+v, want the start home and two listed ones", homes)
	}
	if !homes[0].Active || homes[0].Label != "work-account" {
		t.Fatalf("start home = %+v, want it first, active, labelled by its base name", homes[0])
	}
	for _, h := range homes {
		if h.Label == "" || filepath.IsAbs(h.Label) || strings.Contains(h.Label, userHome) || strings.Contains(h.Label, filepath.Dir(outside)) {
			t.Fatalf("label %q shows a path", h.Label)
		}
		for _, email := range []string{"owner@example.com", "five@example.com", "dev.user@example.com"} {
			if strings.Contains(h.Label, email) {
				t.Fatalf("label %q shows the e-mail %s", h.Label, email)
			}
		}
	}

	got, ok := CodexHomeByLabel(homes, "~/.codex-5")
	if !ok || got.Dir != resolvedDir(five) || got.Active {
		t.Fatalf("by label = %+v, %v; want the listed ~/.codex-5", got, ok)
	}
	for _, notLabel := range []string{five, "~/.codex-9", "", ".codex-5"} {
		if h, ok := CodexHomeByLabel(homes, notLabel); ok {
			t.Fatalf("%q chose %+v; only a listed label chooses a home", notLabel, h)
		}
	}
}
