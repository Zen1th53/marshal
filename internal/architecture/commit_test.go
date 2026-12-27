//go:build external

package architecture

import (
	"os"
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

// The check of finished work reads the two commits of the repository, also when the
// project lies below its top.
func TestCheckWork(t *testing.T) {
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	top := t.TempDir()
	n := Needs{Folder: top + "/shop", Keep: t.TempDir()}
	if err := os.CopyFS(n.Folder, os.DirFS("testdata/shop")); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(path, append([]string{"-C", top, "-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(files map[string]string) string {
		t.Helper()
		written(t, top, files)
		git("add", "-A")
		git("commit", "-q", "--allow-empty", "-m", "work")
		return git("rev-parse", "HEAD")
	}
	git("init", "-q")
	base := commit(nil)
	p := must(New().Open(n))
	defer p.Close()
	work := func(files map[string]string, named ...string) TreeCheck {
		t.Helper()
		result := commit(files)
		git("reset", "-q", "--hard", base)
		return must(p.CheckWork(t.Context(), TreeChange{Named: named, Folder: "src/orders", Base: base, Result: result}))
	}
	clean(t, work(map[string]string{"shop/src/accounts/index.ts": "export const n = 1\n"}, "src/accounts/index.ts"))
	clean(t, work(map[string]string{"shop/src/orders/index.ts": "export const n = 1\n"}))
	finding(t, work(map[string]string{"shop/src/orders/index.ts": "import '../accounts'\n"}),
		"src/orders/index.ts, line 1: orders points sideways to accounts. Only the root may use accounts. Write what orders needs in orders.")
	finding(t, work(map[string]string{"other/x.txt": "x"}), "other/x.txt: This file was changed, but it lies outside the project's folder.")
	finding(t, work(map[string]string{"shop/src/accounts/.env": "A=1"}), "src/accounts/.env: This file was added, but it lies outside orders, the branch of this work.")
}
