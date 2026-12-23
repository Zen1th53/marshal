package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The Marshal chat (the Codex planner) is launched with the control
// centre's own CODEX_HOME, the home in use, so its shell sees it. The default clears
// any value left in the environment.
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

// secondCodexHome is another Codex account than the one in use: the account
// is named only where there are several.
func secondCodexHome() usage.Quota {
	return usage.Quota{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2"}
}

// The Board's limits row names the Codex account in use by its home's
// label, never by an absolute path or an e-mail.
func TestVitalsNameCodexAccountByHomeLabel(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	q := usage.Quota{Provider: "codex", Label: "~/.codex-5", Plan: "Team", Email: "d…@example.com",
		Known: true, AsOf: now, From: "codex session log",
		Windows: []usage.Window{{Label: "wk", LeftPercent: 53, ResetsAt: now.Add(48 * time.Hour)}}}
	visual := boardVisual{now: now, theme: NewTheme(ThemeNoColor, true, true), vitals: vitalsData{
		read: true, quotas: []usage.Quota{q, secondCodexHome()}, installed: map[string]bool{"codex": true},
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

func TestCodexVitalsShowLabelInUnknownAndCompactRows(t *testing.T) {
	now := time.Now()
	q := usage.Quota{Provider: "codex", Label: "~/.codex-5", Reason: usage.ReasonNotSignedIn}
	v := boardVisual{now: now, theme: NewTheme(ThemeNoColor, true, true), vitals: vitalsData{
		read: true, quotas: []usage.Quota{q, secondCodexHome()}, installed: map[string]bool{"codex": true},
	}}
	for _, width := range []int{200, 60} {
		line, _ := v.vitalsLine(width)
		if !strings.Contains(StripANSI(line), q.Label) {
			t.Fatalf("unknown quota at width %d omits account: %q", width, line)
		}
	}
	q.Known, q.Plan = true, "Team"
	q.Windows = []usage.Window{{Label: "wk", LeftPercent: 53, ResetsAt: now.Add(time.Hour)}}
	v.vitals.quotas[0] = q
	line, _ := v.vitalsLine(54)
	text := StripANSI(line)
	if !strings.Contains(text, q.Label) || strings.Contains(text, "codex Team") {
		t.Fatalf("compact quota omits account: %q", line)
	}
}

func TestSlashCodexHomeAcceptsListedLabelWithSpaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	now := time.Now()
	for _, name := range []string{".codex-a@example.com", ".codex-b@example.com", ".codex-local work"} {
		writeLeakCheckCodexHome(t, filepath.Join(home, name), now)
	}
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	w.SetPollingService(app.NewQuotaPollingService(t.TempDir()))
	for _, label := range []string{"~/.codex-local work", "~/.codex-… (2)"} {
		reply, err := NewCommandHandler(w).Handle(t.Context(), "/marshal settings codex-home "+label)
		if err != nil || !strings.Contains(reply, "uses the Codex account "+label) || settingscatalog.UserCodexHome() != label {
			t.Fatalf("setting %q: %q, %v", label, reply, err)
		}
	}
}

func TestCodexSwitchLeavesOldPreflightEvidenceBehind(t *testing.T) {
	t.Setenv("CODEX_HOME", "/old/home")
	ClearAuthPreflightObservations()
	t.Cleanup(ClearAuthPreflightObservations)
	w := NewWorkspace(nil, "project", t.Name())
	defer w.Close()
	RecordAuthPreflightObservation(AuthObservation{Provider: "codex", Status: "NOT_SIGNED_IN"})
	w.markProviderAuthUnavailable("codex", "Codex is not signed in")
	if _, ok := GetAuthPreflightObservation("codex", 0); !ok || w.v2AuthUnavailable()["codex"] == "" {
		t.Fatal("failed to record the original home’s sign-out")
	}
	t.Setenv("CODEX_HOME", "/new/home")
	if _, ok := GetAuthPreflightObservation("codex", 0); ok || w.v2AuthUnavailable()["codex"] != "" {
		t.Fatal("the new account inherited the original home’s sign-out")
	}
}

func TestTmuxChatUsesSelectedCodexHomeAndKeepsOpaqueBinding(t *testing.T) {
	root, homeA, homeB := t.TempDir(), t.TempDir(), t.TempDir()
	history := filepath.Join(homeA, "sessions", "rollout-chat.jsonl")
	if err := os.MkdirAll(filepath.Dir(history), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(history, nil, 0600); err != nil {
		t.Fatal(err)
	}
	env := plannerCodexEnv(nil, homeA)
	if err := saveChatBinding(root, chatBinding{Provider: "codex", Env: env, SessionID: "chat", HistoryPath: history}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statepath.Path(root, "tmux-chat.json"))
	if err != nil || strings.Contains(string(data), homeA) || strings.Contains(string(data), "CODEX_HOME=") {
		t.Fatalf("binding exposed the Codex home: %s, %v", data, err)
	}
	saved := loadChatBinding(root)
	if id, path := saved.plannerSessionFor("codex", root, homeA, marshalChatPolicy{}); id != "chat" || path != history {
		t.Fatalf("same-account resume = %q, %q", id, path)
	}
	t.Setenv("CODEX_HOME", homeB)
	selected, err := (&Workspace{}).plannerCodexHome(t.Context(), "codex", root)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := saved.plannerSessionFor("codex", root, selected, marshalChatPolicy{}); id != "" {
		t.Fatalf("resumed account A from B: %q", id)
	}
	if env := plannerCodexEnv(env, selected); codexHomeFromEnv(root, env) != homeB {
		t.Fatalf("launch environment = %v", env)
	}
}
