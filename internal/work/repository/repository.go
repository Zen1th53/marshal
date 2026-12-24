package repository

import (
	"context"
	"strconv"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// State is how the repository of a folder stands. What git does not tell is 0.
type State struct {
	Branch         string // empty when none is open
	Commit         string // the short name of the last commit; empty when there is none
	Dirty          int    // files that are changed or new
	Added, Removed int    // lines, without those of new files that git does not know
}

// Read reads it. there is false for a folder in no repository. One without a commit
// has a branch already.
func Read(ctx context.Context, git Git, folder string) (s State, there bool) {
	if _, _, code := git(ctx, folder, "rev-parse", "--git-dir"); code != 0 {
		return s, false
	}
	line := func(args ...string) string {
		out, _, code := git(ctx, folder, args...)
		if code != 0 {
			return ""
		}
		return strings.TrimSpace(out)
	}
	s.Branch = line("symbolic-ref", "--quiet", "--short", "HEAD")
	s.Commit = line("rev-parse", "--verify", "--quiet", "--short", "HEAD")
	if out := line("status", "--porcelain"); out != "" {
		s.Dirty = strings.Count(out, "\n") + 1
	}
	if s.Commit == "" {
		return s, true
	}
	for _, l := range strings.Split(line("diff", "--numstat", "--no-ext-diff", "--no-textconv", "HEAD", "--"), "\n") {
		if f := strings.SplitN(l, "\t", 3); len(f) == 3 {
			added, _ := strconv.Atoi(f[0]) // "-" for a file that has no lines
			removed, _ := strconv.Atoi(f[1])
			s.Added, s.Removed = s.Added+added, s.Removed+removed
		}
	}
	return s, true
}

// Remote reports whether the repository has a place on another computer.
func Remote(ctx context.Context, git Git, folder string) bool {
	out, _, code := git(ctx, folder, "remote")
	return code == 0 && strings.TrimSpace(out) != ""
}
