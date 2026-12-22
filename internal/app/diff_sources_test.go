package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiffSourcesAndChangedLines(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=synthetic", "-c", "user.email=synthetic@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a.txt", "one\ntwo\n")
	git("add", ".")
	git("commit", "-qm", "first")
	base := git("rev-parse", "HEAD")
	ids := func() (out []string) {
		sources, err := ListDiffSources(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sources {
			out = append(out, s.ID)
		}
		return out
	}
	// The main branch without an upstream has nothing to compare with.
	if got := strings.Join(ids(), " "); got != "tree "+base {
		t.Fatalf("sources on main: %s", got)
	}
	git("switch", "-qc", "topic")
	write("a.txt", "one\n2\n3\n")
	write("b.bin", "\x00\x01")
	git("add", ".")
	git("commit", "-qm", "second")
	result := git("rev-parse", "HEAD")
	git("switch", "-qc", "merged", "main")
	git("merge", "-q", "--no-ff", "-m", "merge topic", "topic")
	merge := git("rev-parse", "HEAD")
	git("switch", "-q", "topic")
	write("a.txt", "changed\n")
	write("new.txt", "fresh\n")

	if got := strings.Join(ids(), " "); got != "tree branch "+result+" "+base {
		t.Fatalf("sources on topic: %s", got)
	}
	for id, want := range map[string]string{DiffSourceTree: "+changed", DiffSourceBranch: "+3", result: "+3", merge: "+3", base: "+two"} {
		d, err := ReadDiffSource(t.Context(), dir, id)
		if err != nil || d.Cut || !strings.HasPrefix(d.Text, "diff --git ") || !strings.Contains(d.Text, want+"\n") {
			t.Fatalf("%s: %v\n%+v", id, err, d)
		}
		if strings.Contains(d.Text, "b/new.txt\n@@ -0,0 +1,1 @@\n+fresh\n") != (id == DiffSourceTree) {
			t.Fatalf("%s and the new file:\n%s", id, d.Text)
		}
	}
	if _, err := ReadDiffSource(t.Context(), dir, "--output=x"); err == nil {
		t.Fatal("an option passed as a source")
	}
	if n, ok := CountChangedLines(t.Context(), dir, base, result); !ok || n != (ChangedLines{Files: 2, Added: 2, Removed: 1}) {
		t.Fatalf("changed lines = %+v, %v", n, ok)
	}
	if _, ok := CountChangedLines(t.Context(), dir, base, strings.Repeat("0", 40)); ok {
		t.Fatal("figures of a commit that does not exist")
	}
}
