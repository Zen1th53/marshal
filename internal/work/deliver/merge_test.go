package deliver

import (
	"context"
	"strings"
	"testing"
)

func TestMergeChecksBothBranches(t *testing.T) {
	for _, change := range []string{"source", "checkout", "destination", "after", ""} {
		t.Run(change, func(t *testing.T) {
			folder := t.TempDir()
			main, source := "base", "reviewed"
			if change == "source" {
				source = "later"
			}
			listed, updated := false, false
			git := func(_ context.Context, _ string, a ...string) (string, string, int) {
				switch a[0] {
				case "rev-parse":
					if strings.Contains(a[3], "main") {
						return main, "", 0
					}
					return source, "", 0
				case "merge-base":
					return "", "", 1
				case "merge-tree":
					return "tree", "", 0
				case "commit-tree":
					if a[5] != "reviewed" {
						t.Fatal(a)
					}
					return "result", "", 0
				case "worktree":
					listed = true
					if change == "destination" {
						main = "later"
					}
					return "worktree " + folder + "\nbranch refs/heads/main\n", "", 0
				case "symbolic-ref":
					if listed && change == "checkout" {
						return "refs/heads/release", "", 0
					}
					return "refs/heads/main", "", 0
				case "diff-tree", "read-tree":
				case "update-ref":
					if a[3] != "refs/heads/main" || a[4] != "result" || a[5] != "base" {
						t.Fatal(a)
					}
					updated = true
					if change != "after" {
						main = "result"
					}
				default:
					t.Fatal(a)
				}
				return "", "", 0
			}
			_, err := Merge(t.Context(), git, nil, folder, "topic", "main", "Work", "reviewed", func(_, made string) (string, error) { return made, nil })
			if (err == nil) != (change == "") || updated != (change == "" || change == "after") {
				t.Fatal(change, err, updated)
			}
		})
	}
}
