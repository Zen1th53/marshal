package hostgit

import (
	"os"
	"path/filepath"
	"testing"
)

// The Git of the selected developer tools is started directly. Without it, or
// when it cannot be run, the system's own one is.
func TestDeveloperGitIsUsedOnlyWhenItCanRun(t *testing.T) {
	was := developerGit
	t.Cleanup(func() { developerGit = was })
	dir := t.TempDir()
	runs, plain := filepath.Join(dir, "git"), filepath.Join(dir, "plain")
	for path, mode := range map[string]os.FileMode{runs: 0o700, plain: 0o600} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{runs: runs, plain: appleGit, dir: appleGit, filepath.Join(dir, "gone"): appleGit, appleGit: appleGit} {
		developerGit = func() string { return path }
		if got := gitBinary(); got != want {
			t.Errorf("with %s selected, %s is started, want %s", path, got, want)
		}
	}
}
