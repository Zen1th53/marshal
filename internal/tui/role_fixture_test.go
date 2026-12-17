package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/model"
)

// Probe responses precede any argv logging, prompt consumption or worker effects.
const roleModelProbes = `
case "$*" in
 "login status") echo "Logged in using ChatGPT"; exit 0 ;;
 "debug models") echo '{"models":[{"slug":"gpt-6.2-sol","is_default":true,"visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]},{"slug":"gpt-6.2-astra","visibility":"list","supported_reasoning_levels":[{"effort":"minimal"},{"effort":"low"}]}]}'; exit 0 ;;
 "models") case "$0" in *agy) echo gemini-4-neon-high ;; *) echo openai/gpt-6.2-sol ;; esac; exit 0 ;;
 "-p --output-format stream-json --verbose --permission-mode plan --permission-prompts none --max-turns 1 --allowed-tools ") exit 1 ;;
esac
`

func roleCLI(version string) string {
	return "#!/bin/sh\n" + roleModelProbes + `
case "$*" in
 --version) echo '` + version + `'; exit 0 ;;
 --help) echo "  --model <model>  Use an alias (e.g. 'opus' or 'sonnet')"; exit 0 ;;
esac
`
}

func checkedRoleProfile(provider, version string) model.HarnessProfile {
	ids := map[string][]string{"codex": {"gpt-6.2-sol", "gpt-6.2-astra"}, "claude": {"opus", "sonnet", "fable"}, "agy": {"gemini-4-neon-high"}, "opencode": {"openai/gpt-6.2-sol"}}[provider]
	now := time.Now().UTC()
	return model.HarnessProfile{Harness: providerspec.HarnessName(provider), InstalledVersion: version, MarshalVersion: buildversion.Version, DefaultModel: ids[0], SupportedModels: ids, ProbeEvidenceID: "role-fixture", ProbedAt: now, ExpiresAt: now.Add(time.Hour)}
}

func checkRoleFixture(t *testing.T, w *Workspace, provider, version string) {
	t.Helper()
	if w.runtime == nil {
		// Startup-only workspaces still need a store for planner selection.
		_, backing := settingsWorkspace(t)
		w.runtime = backing.runtime
	}
	if err := w.runtime.Store().SaveHarnessProfile(t.Context(), checkedRoleProfile(provider, version)); err != nil {
		t.Fatal(err)
	}
}

func stubRoleModels(t *testing.T, w *Workspace, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, provider := range names {
		version := map[string]string{"codex": "codex-cli 0.159.2", "claude": "2.1.286 (Claude Code)", "agy": "1.2.7", "opencode": "1.18.16"}[provider]
		if err := os.WriteFile(filepath.Join(dir, provider), []byte(roleCLI(version)+"exit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		checkRoleFixture(t, w, provider, version)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	InvalidateProbeCache()
	t.Cleanup(InvalidateProbeCache)
}
