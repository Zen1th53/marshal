package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStateTrackedInGitIsForeignAndCanBeSetAside(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "state.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if StateTrackedInGit(t.Context(), root) {
		t.Fatal("untracked local state reported as foreign")
	}
	run("add", "-f", ".marshal/state.db")
	if !StateTrackedInGit(t.Context(), root) {
		t.Fatal("state committed in the repository not reported")
	}
	name, err := SetStateAside(root)
	if err != nil || name != ".marshal.foreign-backup" {
		t.Fatalf("aside: %q %v", name, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".marshal")); !os.IsNotExist(err) {
		t.Fatal("foreign state still in place")
	}
	if _, err := os.Stat(filepath.Join(root, name, "state.db")); err != nil {
		t.Fatal(err)
	}
}
