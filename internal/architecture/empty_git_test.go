//go:build external

package architecture

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The sandbox of an engine can leave an empty folder .git in the project or above it. That is no
// repository, and the files are read without Git. This test starts git.
func TestEmptyGitFolder(t *testing.T) {
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	p := open(t, nil)
	t.Setenv("PATH", filepath.Dir(path))
	if err := os.Mkdir(filepath.Join(p.folder, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := handMap(t, p)
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Conform(t.Context(), ""); err != nil || !r.Matches {
		t.Fatalf("%+v %v", r, err)
	}
}
