//go:build !governed

package app

import (
	"os"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestPlanAsksOrSaysAfterAReportedLimit(t *testing.T) {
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
		_ = os.WriteFile(tools+"/"+provider, []byte(fixtureCLI("exit 91")), 0o700)
		_ = r.Store().SaveHarnessProfile(t.Context(), model.HarnessProfile{Harness: marshalHarnessName(provider), InstalledVersion: "1.0.0", SupportedModels: []string{"synthetic-model"},
			DefaultModel: "synthetic-model", MarshalVersion: buildversion.Version, ExpiresAt: time.Now().Add(time.Hour), ProbeEvidenceID: "synthetic", ProbedAt: time.Now().UTC(),
			FeatureSupport: map[string]model.FeatureStatus{"sandbox": model.StatusNative, "network": model.StatusNative}})
	}
	for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
		service := r.Marshal()
		saved, _ := service.Store.GetMarshalSettings(t.Context(), service.ProjectID)
		settings := marshal.DefaultSettings()
		settings.WorkMode = mode
		if _, err := service.Store.SetMarshalSettings(t.Context(), service.ProjectID, settings, saved.Revision); err != nil {
			t.Fatal(err)
		}
		providerHealth.Mark("codex", "You've hit your usage limit. Resets in 3h", time.Now().Add(3*time.Hour))
		draft := MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "fix", Worker: "codex", Mode: marshal.Governed}}}
		moves, err := r.prepareWorkerReassignments(t.Context(), &draft)
		if err != nil {
			t.Fatal(err)
		}
		if mode == marshal.WorkModeManual && draft.Tasks[0].Worker != "codex" {
			t.Errorf("Manual: the plan moved the task to %s without the owner's answer", draft.Tasks[0].Worker)
		}
		if mode == marshal.WorkModeAuto && len(draft.workerNotes) != 1 {
			t.Errorf("Auto: the move is said %d times: %+v", len(draft.workerNotes), moves)
		}
	}
}
