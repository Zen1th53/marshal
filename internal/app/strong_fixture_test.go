package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/goalintake"
	"github.com/Zen1th53/marshal/internal/model"
)

// A runtime can create a fresh Marshal service for each turn. Answer discovery
// separately from the simulated turn so probes never consume replies or log argv.
const fixtureProbes = `#!/bin/sh
fixture_probe() {
case "$*" in
 "--version") echo 1.0.0 ;;
 "login status") echo "Logged in using ChatGPT" ;;
 "debug models") echo '{"models":[{"slug":"gpt-6.2-sol","is_default":true},{"slug":"gpt-6.2-astra"}]}' ;;
 "--help") echo "  --model <model>  Use an alias (e.g. 'opus' or 'sonnet')" ;;
 "-p --output-format stream-json --verbose --permission-mode plan --permission-prompts none --max-turns 1 --allowed-tools "*) echo '{"type":"system","subtype":"init","model":"opus"}' ;;
 "models") case "$0" in
   *agy) echo gemini-4-neon-high ;;
   *) echo openai/gpt-6.2-sol; echo openai/gpt-6.2-astra ;;
 esac ;;
 *) return 1 ;;
esac
exit 0
}
fixture_probe "$@"
`

func fixtureCLIForBinary(binary string) string {
	return fixtureCLI(`exec '` + strings.ReplaceAll(binary, "'", `'\''`) + `' "$@"`)
}

func fixtureCLI(turn string) string {
	return fixtureProbes + turn + "\n"
}

// Only delegate actual turns to an executable owned by the test.
func installFixtureCLI(t *testing.T, provider, binary string) {
	t.Helper()
	dir := t.TempDir()
	script := fixtureCLI("exit 91")
	if binary != "" {
		script = fixtureCLIForBinary(binary)
	}
	if err := os.WriteFile(filepath.Join(dir, provider), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func strongFixtureProviders(t *testing.T, r *Runtime, s *MarshalService, names ...string) {
	t.Helper()
	s.WorkerModels = fakeWorkerModels
	if r.providerChecks == nil {
		r.providerChecks = &providerChecks{}
	}
	checks := r.providerChecks
	if checks.active == nil {
		checks.active = map[string]providerCheckKey{}
	}
	if checks.checks == nil {
		checks.checks = map[providerCheckKey]*providerCheck{}
	}
	for _, name := range names {
		key := providerCheckKey{provider: name}
		checks.active[name] = key
		auth := ProviderAuthObservation{Provider: name, Status: AuthStatusSignedIn, ObservedAt: time.Now()}
		checks.checks[key] = &providerCheck{snapshot: ProviderCheck{Auth: auth}}
		catalog, err := fakeWorkerModels(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		installed := s.InstalledVersion
		if installed == nil {
			installed = installedCLIVersion
		}
		version := installed(t.Context(), name)
		if version == "" {
			version = "1.0.0"
		}
		now := s.clock()
		profile := model.HarnessProfile{Harness: marshalHarnessName(name), InstalledVersion: version, MarshalVersion: buildversion.Version, ExpiresAt: now.Add(time.Hour), ProbeEvidenceID: "fixture-probe", ProbedAt: now.UTC()}
		for _, m := range catalog.Models {
			if providers.StrongModelRejection(m) == "" {
				if profile.DefaultModel == "" {
					profile.DefaultModel = m.ID
				}
				profile.SupportedModels = append(profile.SupportedModels, m.ID)
			}
		}
		if profile.DefaultModel == "" {
			t.Fatalf("no strong fixture model for %s", name)
		}
		if err := s.Store.SaveHarnessProfile(t.Context(), profile); err != nil {
			t.Fatal(err)
		}
	}
}

// Use a registered CLI identity even when the execution harness is a mock.
func requiredProcess05TestHarnessName(string) string { return "codex" }
func requiredProcess05PlanRequest(request CreatePlanRequest) CreatePlanRequest {
	request.HarnessCandidates[0].Profile.Harness = "codex"
	request.HarnessCandidates[0].Profile.DefaultModel = "gpt-6.2-sol"
	request.HarnessCandidates[0].Profile.SupportedModels = []string{"gpt-6.2-sol"}
	request.Candidates[0].Model = "gpt-6.2-sol"
	request.HarnessCandidates[0].Provider = "codex"
	request.HarnessCandidates[0].Capacity = goalintake.UnknownCapacity("codex", true)
	request.Candidates[0].Provider = "codex"
	request.Candidates[0].Capacity = goalintake.UnknownCapacity("codex", true)
	for i := range request.Tasks {
		if request.Tasks[i].Instructions == "" {
			request.Tasks[i].Instructions = "Complete the approved task within its exact owned files"
		}
	}
	return request
}

func requiredProcess05TestModelProvider(original string) string {
	if original == "test-harness" {
		return "codex"
	}
	return "claude"
}
