package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// gitRepository is an empty repository on the branch topic, and git in it.
func gitRepository(t *testing.T) (string, func(args ...string)) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=synthetic", "-c", "user.email=synthetic@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "topic")
	return root, git
}

// standInGH puts a program in the place of gh.
func standInGH(t *testing.T, script string) {
	t.Helper()
	gh := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(gh, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	saved := lookPath
	lookPath = func(string) (string, error) { return gh, nil }
	t.Cleanup(func() { lookPath = saved })
}

// What git does not answer stays unknown: no zero is made up.
func TestReadCheckoutKeepsWhatIsUnknown(t *testing.T) {
	if facts, attached := readCheckout(t.Context(), t.TempDir()); attached || facts.Branch != "" || facts.Dirty != nil || facts.Added != nil {
		t.Errorf("no repository: %+v", facts)
	}
	root, git := gitRepository(t)
	if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{0, 1, 2, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	facts, attached := readCheckout(t.Context(), root)
	if !attached || facts.Branch != "topic" || facts.Dirty == nil || *facts.Dirty != 1 || facts.Added != nil || facts.Removed != nil {
		t.Errorf("without a commit: %+v", facts)
	}
	git("add", ".")
	git("commit", "-q", "-m", "first")
	if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{0, 9, 9, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	// A binary file is a change without lines.
	if facts, _ = readCheckout(t.Context(), root); *facts.Dirty != 1 || *facts.Added != 0 || *facts.Removed != 0 {
		t.Errorf("a binary file: dirty %d, +%d −%d", *facts.Dirty, *facts.Added, *facts.Removed)
	}
	git("checkout", "-q", "--detach")
	if facts, attached = readCheckout(t.Context(), root); attached || !strings.HasPrefix(facts.Branch, "detached ") {
		t.Errorf("detached: %+v", facts)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if facts, attached = readCheckout(ended, root); attached || facts.Branch != "" || facts.Dirty != nil {
		t.Errorf("git had no time: %+v", facts)
	}
}

// Only an open pull request is shown, and only when gh says so in time.
func TestOpenPullRequestOnlyWhenKnown(t *testing.T) {
	root, git := gitRepository(t)
	git("remote", "add", "origin", "https://example.com/synthetic.git")
	for name, c := range map[string]struct {
		script string
		want   int
	}{
		"open":          {`echo '{"number":7,"state":"OPEN"}'`, 7},
		"closed":        {`echo '{"number":7,"state":"CLOSED"}'`, 0},
		"merged":        {`echo '{"number":7,"state":"MERGED"}'`, 0},
		"not signed in": {`echo "run gh auth login" >&2; exit 4`, 0},
		"other words":   {`echo hello`, 0},
	} {
		standInGH(t, c.script)
		if got := openPullRequest(t.Context(), root); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	standInGH(t, `exec sleep 60`)
	short, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	if got := openPullRequest(short, root); got != 0 || time.Since(began) > 20*time.Second {
		t.Errorf("without an answer: %d after %v", got, time.Since(began))
	}
	saved := lookPath
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	t.Cleanup(func() { lookPath = saved })
	if got := openPullRequest(t.Context(), root); got != 0 {
		t.Errorf("without gh: %d", got)
	}
}

// While gh is asked about one branch, another one is checked out. The number is
// never kept for the new branch, and no second reading starts beside the first.
func TestBranchChangesWhileGHAnswers(t *testing.T) {
	root, git := gitRepository(t)
	git("remote", "add", "origin", "https://example.com/synthetic.git")
	git("commit", "-q", "--allow-empty", "-m", "first")
	dir := t.TempDir()
	t.Setenv("GH_DIR", dir)
	standInGH(t, `case $(git symbolic-ref --short HEAD) in
topic) echo x >>"$GH_DIR/asked"; while [ ! -e "$GH_DIR/go" ]; do sleep 0.02; done; echo '{"number":7,"state":"OPEN"}';;
*) exit 1;;
esac`)
	w := NewWorkspace(nil, "project", "session")
	t.Cleanup(w.Close)
	s := &w.v2m.branch
	s.root = root
	var ended atomic.Bool
	s.reading = true
	go func() { w.readBranchFacts(t.Context(), root); ended.Store(true) }()
	waitForCrashReport(t, "the question to gh", func() bool { _, err := os.Stat(filepath.Join(dir, "asked")); return err == nil })
	s.mu.Lock()
	reading, facts := s.reading, s.facts
	s.mu.Unlock()
	if !reading || facts.Branch != "topic" || facts.PullRequest != 0 {
		t.Fatalf("while gh is asked: reading %v, %+v", reading, facts)
	}
	git("checkout", "-q", "-b", "other")
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitForCrashReport(t, "the end of the reading", ended.Load)
	s.mu.Lock()
	reading, facts = s.reading, s.facts
	s.mu.Unlock()
	if reading || facts.Branch != "topic" || facts.PullRequest != 7 {
		t.Fatalf("the answer belongs to the branch it was asked about: %+v", facts)
	}
	w.readBranchFacts(t.Context(), root)
	if s.facts.Branch != "other" || s.facts.PullRequest != 0 {
		t.Fatalf("the new branch has the number of the old one: %+v", s.facts)
	}
}
