package settingscatalog

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The worker defaults are settings the owner reads and changes like any
// other: one model and one effort row per provider, with the built-in
// defaults, and OpenCode's set to none until the owner chooses.
func TestWorkerDefaultSettingsRowsAndOpenCodeNoneUntilChosen(t *testing.T) {
	s := marshal.DefaultSettings()
	for key, want := range map[string]string{
		"claude-worker-model":    "sonnet-5.5",
		"claude-worker-effort":   "medium",
		"codex-worker-model":     "gpt-6.2-sol",
		"codex-worker-effort":    "medium",
		"agy-worker-model":       "gemini-4-neon",
		"agy-worker-effort":      "high",
		"opencode-worker-model":  "none",
		"opencode-worker-effort": "none",
	} {
		d, err := Find(key)
		if err != nil {
			t.Fatalf("%s is not a setting: %v", key, err)
		}
		if d.Default != want || Effective(s, key) != want {
			t.Fatalf("%s default = %q, effective = %q, want %q", key, d.Default, Effective(s, key), want)
		}
	}

	next, err := Apply(s, "opencode-worker-model", "ollama/qwen3:latest")
	if err != nil {
		t.Fatal(err)
	}
	next, err = Apply(next, "antigravity-worker-effort", "medium")
	if err != nil {
		t.Fatal(err)
	}
	if got := Effective(next, "opencode-worker-model"); got != "ollama/qwen3:latest" {
		t.Fatalf("opencode model after the owner chose = %q", got)
	}
	if model, effort := next.WorkerDefault("agy"); model != "gemini-4-neon" || effort != "medium" {
		t.Fatalf("agy default after its effort was set = %q %q", model, effort)
	}
	if got := Effective(s, "opencode-worker-model"); got != "none" {
		t.Fatalf("applying changed the caller's settings: %q", got)
	}

	// none names no default; default restores the built-in one.
	next, err = Apply(next, "codex-worker-model", "none")
	if err != nil {
		t.Fatal(err)
	}
	if model, effort := next.WorkerDefault("codex"); model != "" || effort != "medium" {
		t.Fatalf("codex with model none = %q %q", model, effort)
	}
	next, err = Apply(next, "codex-worker-model", "default")
	if err != nil || Effective(next, "codex-worker-model") != "gpt-6.2-sol" {
		t.Fatalf("codex model after default = %q, %v", Effective(next, "codex-worker-model"), err)
	}
	if _, err := Apply(s, "claude-worker-model", "--dangerously-skip-permissions"); err == nil {
		t.Fatal("an option was accepted as a model name")
	}

	rows := map[string]Row{}
	for _, r := range Rows(next, 1) {
		rows[r.Key] = r
	}
	if rows["opencode-worker-model"].Effective != "ollama/qwen3:latest" || rows["claude-worker-effort"].Effective != "medium" {
		t.Fatalf("rows = %+v %+v", rows["opencode-worker-model"], rows["claude-worker-effort"])
	}
}
