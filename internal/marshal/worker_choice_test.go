package marshal

import "testing"

// The per-provider worker defaults are owner settings: the built-in values
// until the owner sets his own, and OpenCode has none until chosen.
func TestWorkerDefaultsComeFromSettingsAndOpenCodeHasNoneUntilChosen(t *testing.T) {
	s := DefaultSettings()
	for provider, want := range map[string][2]string{
		"claude":      {"sonnet-5.5", "medium"},
		"codex":       {"gpt-6.2-sol", "medium"},
		"agy":         {"gemini-4-neon", "high"},
		"antigravity": {"gemini-4-neon", "high"},
		"claude-code": {"sonnet-5.5", "medium"},
		"opencode":    {"", ""},
	} {
		if model, effort := s.WorkerDefault(provider); model != want[0] || effort != want[1] {
			t.Fatalf("%s default = %q %q, want %q %q", provider, model, effort, want[0], want[1])
		}
	}
	if s.WorkerModels != "" || s.WorkerEfforts != "" {
		t.Fatalf("default settings store worker defaults: %q %q", s.WorkerModels, s.WorkerEfforts)
	}

	// The owner chooses OpenCode's model, and another model and effort for Codex.
	if err := s.SetWorkerDefaultModel("opencode", "ollama/qwen3:latest"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkerDefaultModel("codex", "gpt-6.2-astra"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkerDefaultEffort("codex", "HIGH"); err != nil {
		t.Fatal(err)
	}
	if model, effort := s.WorkerDefault("opencode"); model != "ollama/qwen3:latest" || effort != "" {
		t.Fatalf("opencode after the owner chose = %q %q", model, effort)
	}
	if model, effort := s.WorkerDefault("codex"); model != "gpt-6.2-astra" || effort != "HIGH" {
		t.Fatalf("codex after the owner chose = %q %q", model, effort)
	}
	if model, effort := s.WorkerDefault("claude"); model != "sonnet-5.5" || effort != "medium" {
		t.Fatalf("claude changed with another provider's setting: %q %q", model, effort)
	}

	// none names no default; default restores the built-in one.
	if err := s.SetWorkerDefaultModel("claude", "none"); err != nil {
		t.Fatal(err)
	}
	if model, effort := s.WorkerDefault("claude"); model != "" || effort != "medium" {
		t.Fatalf("claude with model none = %q %q", model, effort)
	}
	if err := s.SetWorkerDefaultModel("claude", "default"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkerDefaultModel("codex", ""); err != nil {
		t.Fatal(err)
	}
	if model, _ := s.WorkerDefault("claude"); model != "sonnet-5.5" {
		t.Fatalf("claude after default = %q", model)
	}
	if model, effort := s.WorkerDefault("codex"); model != "gpt-6.2-sol" || effort != "HIGH" {
		t.Fatalf("codex after its model was reset = %q %q", model, effort)
	}

	// A value that is not one plain name, or an unknown provider, is refused
	// and changes nothing.
	before := s
	for _, bad := range []string{"--dangerous", "two words", "a,b", "a=b", "x;y"} {
		if err := s.SetWorkerDefaultModel("codex", bad); err == nil {
			t.Fatalf("model %q accepted", bad)
		}
	}
	if err := s.SetWorkerDefaultEffort("gemini", "high"); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if s.WorkerModels != before.WorkerModels || s.WorkerEfforts != before.WorkerEfforts {
		t.Fatalf("a refused value changed the settings: %q %q", s.WorkerModels, s.WorkerEfforts)
	}
}

// A reassignment carries its worker as "provider [model] [effort]".
func TestParseWorkerSpecReadsProviderModelAndEffort(t *testing.T) {
	for spec, want := range map[string][3]string{
		"agy":                      {"agy", "", ""},
		"agy gemini-4-neon":        {"agy", "gemini-4-neon", ""},
		" agy  gemini-4-neon high": {"agy", "gemini-4-neon", "high"},
	} {
		provider, model, effort, err := ParseWorkerSpec(spec)
		if err != nil || provider != want[0] || model != want[1] || effort != want[2] {
			t.Fatalf("%q = %q %q %q, %v", spec, provider, model, effort, err)
		}
	}
	for _, bad := range []string{"", "   ", "agy gemini-4-neon high extra", "agy --model", "agy a;b"} {
		if _, _, _, err := ParseWorkerSpec(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	if got := WorkerWords("agy", "gemini-4-neon", "high"); got != "agy gemini-4-neon high" {
		t.Fatalf("words = %q", got)
	}
	if got := WorkerWords("opencode", "", ""); got != "opencode" {
		t.Fatalf("words without a choice = %q", got)
	}
}

// A task shows its choice only for the worker it was made for.
func TestTaskWorkerChoiceBelongsToItsWorker(t *testing.T) {
	task := Task{Worker: "agy", WorkerChoice: &WorkerChoice{Provider: "antigravity", Model: "gemini-4-neon", Effort: "high", ModelArg: "gemini-4-neon-high"}}
	if model, effort := task.WorkerModelEffort(); model != "gemini-4-neon" || effort != "high" {
		t.Fatalf("choice for its own worker = %q %q", model, effort)
	}
	task.Worker = "codex"
	if model, effort := task.WorkerModelEffort(); model != "" || effort != "" {
		t.Fatalf("choice followed the task to another worker: %q %q", model, effort)
	}
	if task.WorkerChoiceFor("agy") == nil || task.WorkerChoiceFor("claude") != nil {
		t.Fatal("WorkerChoiceFor does not match the choice's provider")
	}
}
