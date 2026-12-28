//go:build unix

package work

import (
	"context"
	"slices"
	"testing"
)

// Tasks said that there is no commit yet, and offered no button for it. The first commit was made
// while the page asked: Git had none at the first question, and had it at the next one.
func TestACommitThatIsMadeMeanwhileCounts(t *testing.T) {
	h := connected(Needs{Folder: t.TempDir(), WorkersFolder: t.TempDir(), Store: memory()})
	defer h.Close()
	asked, never := 0, false
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch {
		case slices.Contains(a, "HEAD^{commit}"):
			if asked++; asked == 1 || never {
				return "", "", 1
			}
			return "base", "", 0
		case slices.Contains(a, "--is-inside-work-tree"):
			return "true", "", 0
		case a[0] == "rev-list" && !never:
			return "base", "", 0
		}
		return "", "", 0
	}
	if build := h.Functions(t.Context())[1]; !build.Ready || build.Why != "" {
		t.Errorf("there is a commit, and still: %+v", build)
	}
	never = true
	if build := h.Functions(t.Context())[1]; build.Ready || build.Prepare == nil {
		t.Errorf("no commit and nothing offered: %+v", build)
	}
}
