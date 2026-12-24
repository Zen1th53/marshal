package work

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/repository"
)

// Repository is how the user's own folder stands, for a status line. A figure that is
// 0 may also be one that git did not tell.
type Repository struct {
	Branch         string // the open one; empty when none is
	Commit         string // the short name of the last commit, to be shown when no branch is open; may be empty
	Dirty          int    // how many files are changed or new and in no commit
	Added, Removed int    // lines in no commit, without those of new files
	PullRequest    int    // the last known number of the branch's open pull request, or 0; see Head.PullRequest
}

// Repository reads the open branch and what is changed, by git alone. It is false for a
// folder without a Git repository. In a very large project it can take a moment.
func (h *Head) Repository(ctx context.Context) (Repository, bool) {
	s, there := repository.Read(ctx, git.Run, h.needs.Folder)
	r := Repository{Branch: s.Branch, Commit: s.Commit, Dirty: s.Dirty, Added: s.Added, Removed: s.Removed}
	h.mu.Lock()
	defer h.mu.Unlock()
	r.PullRequest = h.pulls[s.Branch].number
	return r, there
}

type pullRequest struct {
	number int
	asked  time.Time
}

// pullEvery is how long an answer of GitHub about one branch counts.
const pullEvery = 3 * time.Minute

// PullRequest is the number of the open pull request of the open branch, or 0 when
// there is none or nobody can tell. It asks GitHub through the user's own gh program
// where that is installed, at most once in 3 minutes for a branch, and never for a
// repository that is only on this computer. It can take 15 seconds, so nothing that is
// being drawn may wait for it. Repository has the number from then on.
func (h *Head) PullRequest(ctx context.Context) int {
	h.pull.Lock()
	defer h.pull.Unlock()
	branch, _, code := git.Run(ctx, h.needs.Folder, "symbolic-ref", "--quiet", "--short", "HEAD")
	if code != 0 || !repository.Remote(ctx, git.Run, h.needs.Folder) {
		return 0
	}
	branch = strings.TrimSpace(branch)
	h.mu.Lock()
	last := h.pulls[branch]
	h.mu.Unlock()
	if !last.asked.IsZero() && time.Since(last.asked) < pullEvery {
		return last.number
	}
	number, told := h.askPull(ctx, h.needs.Folder)
	if !told {
		return last.number
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pulls[branch] = pullRequest{number: number, asked: time.Now()}
	return number
}
