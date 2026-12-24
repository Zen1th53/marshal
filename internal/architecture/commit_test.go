//go:build external

package architecture

import (
	"os/exec"
	"strings"
	"testing"
)

// This test starts git.
func TestAtACommit(t *testing.T) {
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	folder := strings.TrimSuffix(path, "/git")
	p := open(t, nil)
	t.Setenv("PATH", folder)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command(path, append([]string{"-C", p.folder, "-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	m := handMap(t, p) // the files are now listed by git
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	change(t, p, "cmd/shop/main.go", "store.Load()", "struct{ Prices []int }{}")
	change(t, p, "cmd/shop/main.go", "\t\"example.org/shop/internal/store\"\n", "")
	if r, err := p.Conform(t.Context(), "HEAD"); err != nil || !r.Matches {
		t.Errorf("%+v %v", r, err)
	}
	if r, err := p.Conform(t.Context(), ""); err != nil || r.Matches {
		t.Errorf("%+v %v", r, err)
	}
	if r, err := p.ConformSince(t.Context(), "HEAD", "HEAD"); err != nil || len(r.Findings) != 0 {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := p.Conform(t.Context(), "--output=x"); err == nil {
		t.Error("took an option for a commit")
	}
}
