package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

func TestBranchFactsReachTheStatusLine(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=synthetic", "-c", "user.email=synthetic@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "topic")
	write("a.txt", "one\ntwo\n")
	git("add", "a.txt")
	git("commit", "-q", "-m", "first")
	write("a.txt", "one\nthree\nfour\n")
	write("b.txt", "new\n")

	gh := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(gh, []byte("#!/bin/sh\necho '{\"number\":707,\"state\":\"OPEN\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	saved := lookPath
	lookPath = func(string) (string, error) { return gh, nil }
	t.Cleanup(func() { lookPath = saved })

	facts, attached := readCheckout(t.Context(), root)
	if !attached {
		t.Fatal("no branch")
	}
	if n := openPullRequest(t.Context(), root); n != 0 {
		t.Fatalf("asked about a repository without a remote: %d", n)
	}
	git("remote", "add", "origin", "https://example.com/synthetic.git")
	facts.PullRequest = openPullRequest(t.Context(), root)

	view := console.StatusView{StatusEditor: console.StatusEditor{Preference: settingscatalog.ConsolePreference{Layout: settingscatalog.StatusLayout("branch")}}}
	if line := view.Line(vm.Board{Repo: facts}, 60); !strings.Contains(line, " topic ?2 +2 −1 · PR #707 ") {
		t.Fatalf("status line %q", line)
	}
}
