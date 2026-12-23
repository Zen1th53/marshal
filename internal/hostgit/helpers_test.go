package hostgit

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// Only a command that never reads file contents through a helper may skip the
// look at the helper settings.
func TestOnlyPlainReadsSkipTheHelperSettings(t *testing.T) {
	for _, args := range []string{
		"rev-parse HEAD", "rev-parse --verify HEAD^{commit}", "merge-base HEAD main", "cat-file -t HEAD",
		"ls-files --cached -z", "ls-files --cached --ignored --exclude-standard -z",
	} {
		if !runsNoHelper(strings.Fields(args)) {
			t.Errorf("git %s looks for helpers it cannot run", args)
		}
	}
	for _, args := range []string{
		"", "status", "status --porcelain", "diff HEAD", "show HEAD", "log -1", "merge main", "merge --abort", "cherry-pick HEAD",
		"checkout main", "add a", "commit -m x", "reset --hard", "worktree add x", "stash", "archive HEAD", "grep x",
		"cat-file", "cat-file -t", "cat-file -p HEAD", "cat-file --filters HEAD:a", "cat-file --textconv HEAD:a", "cat-file -t HEAD --filters",
		"ls-files", "ls-files -z --cached", "ls-files --cached --modified", "ls-files --cached --others", "ls-files --cached --eol",
		"-c x=y rev-parse HEAD",
	} {
		if runsNoHelper(strings.Fields(args)) {
			t.Errorf("git %s skips the look at the helper settings", args)
		}
	}
}

// A repository with a filter: the plain reads work and carry none of its
// settings, every other command has the filter switched off.
func TestPlainReadsWorkBesideAFilter(t *testing.T) {
	repo := testgit.New(t)
	if out, err := exec.Command("git", "-C", repo.Path(), "config", "filter.fixture.clean", "false").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for args, inspected := range map[string]bool{
		"rev-parse HEAD": false, "cat-file -t HEAD": false, "ls-files --cached -z": false, "status --porcelain": true, "diff HEAD": true,
	} {
		cmd, err := Command(t.Context(), repo.Path(), strings.Fields(args)...)
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(cmd.Args, "filter.fixture.clean="); got != inspected {
			t.Errorf("git %s: the filter is switched off: %v, want %v", args, got, inspected)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("git %s: %v: %s", args, err, out)
		}
	}
}
