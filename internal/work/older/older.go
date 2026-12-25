package older

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// An older Marshal put the branches of a run into a folder of the run's own. The
// present one has no second "/" in its names.
var made = regexp.MustCompile(`^(marshal(?:-extreme)?/(?:RUN-|run-|lane-)[^/]+)/.`)

// Run is the part of a branch's name that all branches of its run have, or empty for a
// branch that no older Marshal made.
func Run(branch string) string {
	if found := made.FindStringSubmatch(branch); found != nil {
		return found[1]
	}
	return ""
}

// Holders are for each branch the other ones that have all of its work, by names.
type Holders map[string][]string

// Look finds the holders of these branches among all of the repository.
func Look(ctx context.Context, git Git, top string, branches []string) Holders {
	found := Holders{}
	for _, branch := range branches {
		out, _, _ := git(ctx, top, "for-each-ref", "--contains=refs/heads/"+branch, "--format=%(objectname) %(refname:lstrip=2)", "refs/heads")
		tips := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			tip, name, _ := strings.Cut(line, " ")
			tips[name] = tip
		}
		for name, tip := range tips {
			// Of two that are the same, one stands for both.
			if name != branch && (tip != tips[branch] || first(name, branch) < 0) {
				found[branch] = append(found[branch], name)
			}
		}
	}
	return found
}

// first prefers a run's own branch to the copy that a single worker had.
func first(a, b string) int {
	lane := func(name string) int { return strings.Count(name, "/lane-") }
	return cmp.Or(cmp.Compare(lane(a), lane(b)), cmp.Compare(a, b))
}

// Whole are those of these branches whose work is in no other one of them.
func (h Holders) Whole(branches []string) (whole []string) {
	for _, branch := range branches {
		if !slices.ContainsFunc(h[branch], func(other string) bool { return slices.Contains(branches, other) }) {
			whole = append(whole, branch)
		}
	}
	return whole
}

// Folders are the work folders that an older Marshal still has in this project.
func Folders(project string) (paths []string) {
	for _, state := range []string{".marshal", ".marshal-extreme"} {
		for _, kind := range []string{"worktrees", "branches"} {
			home, err := filepath.EvalSymlinks(filepath.Join(project, state, kind))
			if err != nil {
				continue
			}
			entries, _ := os.ReadDir(home)
			for _, e := range entries {
				path := filepath.Join(home, e.Name())
				if e.IsDir() && strings.HasPrefix(e.Name(), "TASK-") && !slices.Contains(paths, path) {
					paths = append(paths, path)
				}
			}
		}
	}
	return paths
}
