package usage

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeCodexAuthAs is a ChatGPT sign-in whose id_token names a user and a
// workspace, the identity CodexHomes compares homes by.
func writeCodexAuthAs(t *testing.T, home, email, user, account string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	auth := map[string]any{"chatgpt_plan_type": "plus"}
	if user != "" {
		auth["chatgpt_user_id"] = user
	}
	if account != "" {
		auth["chatgpt_account_id"] = account
	}
	claims, _ := json.Marshal(map[string]any{"email": email, "https://api.openai.com/auth": auth})
	raw, _ := json.Marshal(map[string]any{
		"auth_mode": "chatgpt", "last_refresh": now.UTC().Format(time.RFC3339),
		"tokens": map[string]any{"access_token": "tok-LEAKCHECK-a", "refresh_token": "tok-LEAKCHECK-r",
			"id_token": "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"},
	})
	if err := os.WriteFile(filepath.Join(home, "auth.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A home named after an account redacts the email;
// two homes that redact alike keep apart labels, since a label is the key.
func TestCodexHomesMaskEmailInLabel(t *testing.T) {
	user := t.TempDir()
	writeCodexAuthAs(t, filepath.Join(user, ".codex"), "dev@example.com", "user-a", "ws-a")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-dev.user@example.com"), "dev.user@example.com", "user-b", "ws-b")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-alice@example.com"), "alice@example.com", "user-c", "ws-c")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-alina@example.com"), "alina@example.com", "user-d", "ws-d")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-x@y@example.com"), "dev@example.com", "user-e", "ws-e")
	homes := CodexHomes(user, filepath.Join(user, ".codex"))
	var labels []string
	seen := map[string]bool{}
	for _, h := range homes {
		labels = append(labels, h.Label)
		if seen[h.Label] {
			t.Errorf("label %q is listed twice", h.Label)
		}
		seen[h.Label] = true
		if strings.Contains(h.Label, "@") {
			t.Errorf("label %q shows an email", h.Label)
		}
	}
	want := []string{"~/.codex", "~/.codex-…", "~/.codex-… (2)", "~/.codex-… (3)", "~/.codex-… (4)"}
	if strings.Join(labels, "|") != strings.Join(want, "|") {
		t.Fatalf("labels = %q, want %q", labels, want)
	}
	// Selecting a suffixed home keeps its label when it becomes active.
	second, _ := CodexHomeByLabel(homes, "~/.codex-… (2)")
	if got := CodexHomes(user, second.Dir)[0].Label; got != second.Label {
		t.Fatalf("label changed when activated: %q to %q", second.Label, got)
	}
	// The active home, given anywhere, is redacted the same way.
	work := filepath.Join(user, "accounts", "dev.user@example.com")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := CodexHomes(user, work)[0].Label; got != "~/accounts/…" {
		t.Fatalf("active label = %q", got)
	}
	if got := CodexHomes("", work)[0].Label; got != "…" {
		t.Fatalf("outside-home label = %q", got)
	}
}

// A home signed in as the same account as one already listed (a copy of
// ~/.codex, or a second sign-in) is not listed again, and Marshal never
// starts codex app-server in a home it cannot tell apart from another.
func TestCodexHomesSkipSameAccount(t *testing.T) {
	user := t.TempDir()
	writeCodexAuthAs(t, filepath.Join(user, ".codex"), "dev@example.com", "user-a", "ws-a")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-backup"), "dev@example.com", "user-a", "ws-a")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-2"), "other@example.com", "user-b", "ws-b")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-3"), "other@example.com", "user-b", "ws-b")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-team"), "dev@example.com", "user-a", "ws-team")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-noid"), "dev@example.com", "", "")
	writeCodexAuthAs(t, filepath.Join(user, ".codex-noid2"), "dev@example.com", "", "")
	homes := CodexHomes(user, filepath.Join(user, ".codex"))
	var got []string
	for _, h := range homes {
		entry := h.Label
		if h.Refresh {
			entry += " refresh"
		}
		got = append(got, entry)
	}
	want := []string{"~/.codex refresh", "~/.codex-2 refresh", "~/.codex-noid", "~/.codex-noid2", "~/.codex-team refresh"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("homes = %q, want %q", got, want)
	}
	// An active home whose identity cannot be read is still refreshed: it
	// is the home workers use.
	if homes := CodexHomes(user, filepath.Join(user, ".codex-noid")); !homes[0].Refresh || homes[0].Label != "~/.codex-noid" {
		t.Fatalf("active home = %+v", homes[0])
	}
}
