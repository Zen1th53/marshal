//go:build !governed

package app

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// In Auto a plan never gives a task to a provider without limit while another
// one has room, and says each move once. In Manual the task keeps its provider,
// because its build asks the owner.
func TestPlanMovesATaskOffALimitedProviderOnlyInAuto(t *testing.T) {
	const moved = "Codex has no limit left: the build of fix moved to Claude."
	for name, tc := range map[string]struct {
		mode   marshal.WorkMode
		worker string
		said   []string
	}{
		"Auto":   {marshal.WorkModeAuto, "claude", []string{moved}},
		"Manual": {marshal.WorkModeManual, "codex", nil},
	} {
		t.Run(name, func(t *testing.T) {
			ResetProviderCooldowns()
			t.Cleanup(ResetProviderCooldowns)
			repo := runtimeRepo(t)
			if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
				t.Fatal(err)
			}
			r, err := Open(t.Context(), repo.Path())
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			tools := t.TempDir()
			t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
			for _, provider := range []string{"codex", "claude"} {
				if err := os.WriteFile(tools+"/"+provider, []byte(fixtureCLI("exit 91")), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := r.Store().SaveHarnessProfile(t.Context(), model.HarnessProfile{Harness: marshalHarnessName(provider), InstalledVersion: "1.0.0", SupportedModels: []string{"synthetic-model"},
					DefaultModel: "synthetic-model", MarshalVersion: buildversion.Version, ExpiresAt: time.Now().Add(time.Hour), ProbeEvidenceID: "synthetic", ProbedAt: time.Now().UTC(),
					FeatureSupport: map[string]model.FeatureStatus{"sandbox": model.StatusNative, "network": model.StatusNative}}); err != nil {
					t.Fatal(err)
				}
				if !r.currentVerifiedWorker(t.Context(), provider) {
					t.Fatalf("%s: %s", provider, r.workerIneligibilityReason(t.Context(), provider))
				}
			}
			left := func(provider string) (int, bool) {
				if provider == "codex" {
					return 0, true
				}
				return 60, true
			}
			r.quotaLeft.Store(&left)
			service := r.Marshal()
			settings := marshal.DefaultSettings()
			settings.WorkMode = tc.mode
			if _, err := service.Store.SetMarshalSettings(t.Context(), service.ProjectID, settings, 0); err != nil {
				t.Fatal(err)
			}
			draft := MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "fix", Worker: "codex", Mode: marshal.Governed}}}
			if _, err := r.prepareWorkerReassignments(t.Context(), &draft); err != nil {
				t.Fatal(err)
			}
			var said []string
			service.RecordActivity = func(line string) { said = append(said, line) }
			service.recordManualWorkerNotes(draft)
			if draft.Tasks[0].Worker != tc.worker || !slices.Equal(said, tc.said) {
				t.Errorf("the task is on %s, said %q", draft.Tasks[0].Worker, said)
			}
		})
	}
}
