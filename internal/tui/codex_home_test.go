package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// The Marshal chat (the Codex planner) is launched with the control
// centre's own CODEX_HOME, the home in use, so its shell sees it; an unset
// variable is left out, never passed empty.
func TestProviderHomeEnvCarriesCodexHomeInUse(t *testing.T) {
	env := map[string]string{"CODEX_HOME": "/homes/codex-5", "HOME": "/home/owner"}
	got := providerHomeEnv(func(key string) string { return env[key] })
	if want := []string{"CODEX_HOME=/homes/codex-5", "HOME=/home/owner"}; !slices.Equal(got, want) {
		t.Fatalf("chat environment = %q, want %q", got, want)
	}
	delete(env, "CODEX_HOME")
	if got = providerHomeEnv(func(key string) string { return env[key] }); !slices.Equal(got, []string{"HOME=/home/owner"}) {
		t.Fatalf("chat environment without a CODEX_HOME = %q", got)
	}
}

// The Board's limits row names the Codex account in use by its home's
// label, never by an absolute path or an e-mail.
func TestVitalsNameCodexAccountByHomeLabel(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	q := usage.Quota{Provider: "codex", Label: "~/.codex-5", Plan: "Team", Email: "d…@example.com",
		Known: true, AsOf: now, From: "codex session log",
		Windows: []usage.Window{{Label: "wk", LeftPercent: 53, ResetsAt: now.Add(48 * time.Hour)}}}
	visual := boardVisual{now: now, theme: NewTheme(ThemeNoColor, true, true), vitals: vitalsData{
		read: true, quotas: []usage.Quota{q}, installed: map[string]bool{"codex": true},
	}}
	line, _ := visual.vitalsLine(200)
	text := StripANSI(line)
	if !strings.Contains(text, "codex Team ~/.codex-5 ") || !strings.Contains(text, "53% left") {
		t.Fatalf("the limits row does not name the Codex account: %s", text)
	}
	if strings.Contains(text, "@") || strings.Contains(text, "/Users/") || strings.Contains(text, "/home/") {
		t.Fatalf("the limits row shows an e-mail or a path: %s", text)
	}
	// At every width, a row that names codex and its plan names the account.
	for width := 200; width >= 30; width -= 5 {
		narrow, _ := visual.vitalsLine(width)
		text = StripANSI(narrow)
		if strings.Contains(text, "codex Team") && !strings.Contains(text, "codex Team ~/.codex-5 ") {
			t.Fatalf("w=%d: the limits row names codex without its account: %s", width, text)
		}
		if strings.Contains(text, "@") {
			t.Fatalf("w=%d: the limits row shows an e-mail: %s", width, text)
		}
	}
	for label, want := range map[string]string{
		"~/.codex-5":            "~/.codex-5",
		"work-account":          "work-account",
		"/Users/owner/.codex-5": "",
		"":                      "",
	} {
		if got := codexAccountName(label); got != want {
			t.Fatalf("codexAccountName(%q) = %q, want %q", label, got, want)
		}
	}
}
