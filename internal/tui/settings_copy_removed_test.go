//go:build linux

package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/doctor"
)

// A settings copy that is removed while Marshal runs stops the next check of the
// project: the screen names the file and the command. With the file back, r goes on.
func TestSettingsCopyRemovedWhileMarshalRuns(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "copy-removed")
	t.Cleanup(w.Close)
	fakeProviderCLIs(t, "codex")
	w.workDir = rt.ProjectRoot()
	orig := launchDoctor
	t.Cleanup(func() { launchDoctor = orig })
	// Only the rows of the settings copies: the machine's own do not matter here.
	launchDoctor = func(ctx context.Context, root string, options doctor.Options) doctor.Report {
		report := doctor.Check(ctx, root, options)
		report.Results = slices.DeleteFunc(report.Results, func(r doctor.Result) bool {
			return r.Name != "pack" && r.Name != "runtime_version" && r.Name != "policy"
		})
		return report
	}
	w.runLaunchCheck(t.Context())
	if w.launchBlocked() {
		t.Fatalf("the project is blocked at first: %q", w.launchBlockers())
	}
	for _, name := range []string{constitution.CorePackVersion, constitution.CoreRuntimeVersion, constitution.CoreCapabilities} {
		path := filepath.Join(rt.ProjectRoot(), name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		w.runLaunchCheck(t.Context())
		want := "I can't fix this safely: " + name + " is missing. Run marshal init, then press r."
		if !w.launchBlocked() || !slices.Contains(w.launchBlockers(), want) {
			t.Errorf("%s: blocked %v, %q", name, w.launchBlocked(), w.launchBlockers())
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		w.retryLaunchCheck()
		waitUntil(t, "the check after r", func() bool {
			w.launch.mu.Lock()
			defer w.launch.mu.Unlock()
			return w.launch.phase == launchReady
		})
	}
}
