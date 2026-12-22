package webboard

import "github.com/Zen1th53/marshal/internal/board/vm"

// StatusBranch is the project's checkout for the status line. An absent figure
// is not known.
type StatusBranch struct {
	Branch      string `json:"branch"`
	Dirty       *int   `json:"dirty,omitempty"`
	Added       *int   `json:"added,omitempty"`
	Removed     *int   `json:"removed,omitempty"`
	PullRequest int    `json:"pullRequest,omitempty"`
}

func statusBranch(r *vm.RepoStatus) *StatusBranch {
	if r == nil {
		return nil
	}
	return &StatusBranch{Branch: plain(r.Branch, DetailChars), Dirty: r.Dirty, Added: r.Added, Removed: r.Removed, PullRequest: r.PullRequest}
}
