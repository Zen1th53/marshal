package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// Antigravity's own check lets it plan only where it has no other check, and
// only in the default edition. It never lets it build or review.
func TestAntigravityNativeCheckIsForPlanningOnly(t *testing.T) {
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
--version) printf 'native-probe-version\n'; exit 0;;
--help) printf '%s\n' '--print --output-format --model --mode --conversation --sandbox --new-project --disable-slash-commands'; exit 0;;
models) printf 'gemini-4-argon-high\tGemini 4 Argon (High)\n'; exit 0;;
esac
printf '%s\n' '{"status":"SUCCESS","conversation_id":"synthetic","response":"MARSHAL_PROBE_OK"}'
`
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	native, err := rt.VerifyNativeAgyWorker(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	confined := native
	confined.FeatureSupport = map[string]model.FeatureStatus{"headless": model.StatusNative, "accept-edits": model.StatusNative, "sandbox": model.StatusNative, "network": model.StatusNative}
	service := rt.Marshal()
	for role, plans := range map[string]bool{"planner": hostEdition() == hostEditionDefault && AgyVerifiesNatively(), "builder": false, "reviewer": false} {
		if got := service.passedRoleCheck(t.Context(), role, "agy", &native); got != plans {
			t.Errorf("%s with the native check: %v, want %v", role, got, plans)
		}
		if !service.passedRoleCheck(t.Context(), role, "agy", &confined) {
			t.Errorf("%s is refused with the confined check", role)
		}
	}
}
