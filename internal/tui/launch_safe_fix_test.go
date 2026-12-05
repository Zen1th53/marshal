package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/project"
)

// The launch fix makes what the state folder holds private too, not only
// the folder: the knowledge index and the architecture review refuse a loose
// entry anywhere below it.
func TestLaunchSafeFixPermissionsWholeTree(t *testing.T) {
	marshalDir := filepath.Join(t.TempDir(), ".marshal")
	knowledge := filepath.Join(marshalDir, "knowledge")
	if err := os.MkdirAll(knowledge, 0o700); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(knowledge, "index-v1.db")
	if err := os.WriteFile(index, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{marshalDir: 0o777, knowledge: 0o777, index: 0o666} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	lay := project.Layout{RuntimeDir: marshalDir, Artifacts: filepath.Join(marshalDir, "artifacts")}
	report := doctor.Report{Verdict: doctor.Fail, Results: []doctor.Result{{Name: "permissions", Verdict: doctor.Fail}}}
	fixed := launchSafeFix(lay, report)
	if len(fixed) != 1 || !strings.Contains(fixed[0], "3 entries") {
		t.Fatalf("fixed = %#v, want one line naming 3 entries", fixed)
	}
	for _, path := range []string{marshalDir, knowledge, index} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s mode = %04o, want owner-only", path, info.Mode().Perm())
		}
	}
}
