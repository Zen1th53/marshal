package work

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/ownership"
	"github.com/Zen1th53/marshal/internal/work/prepare"
)

// dropFolder takes the folder of a new branch out of the user's branch again after the work that it
// was grown for was declined, and says what became of it. It leaves alone what anybody else can still
// need. Its caller holds the folders and has saved the decision.
func (h *Head) dropFolder(ctx context.Context, k kept) string {
	folder := k.Scope.Folder
	if h.needs.DropBranch == nil || folder == "" || k.Scope.root() {
		return ""
	}
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil || place.Branch == "" || place.Branch != k.Into {
		return "" // another branch is open, and only what is open can be changed
	}
	runs, err := h.everyRun()
	if err != nil {
		return ""
	}
	for _, r := range runs {
		if r.State == RunAccepted && r.Scope.Head == k.Scope.Head {
			return "" // it is not new any more
		}
		started := r.State == Running || r.Branch != "" && !r.Empty
		if r.ID != k.ID && started && r.State != RunAccepted && r.State != RunDeclined && r.Newer == "" && r.Scope.Folder != "" && ownership.Overlap(folder, r.Scope.Folder) {
			return ""
		}
	}
	tasks, err := h.TaskList()
	if err != nil || slices.ContainsFunc(tasks, func(p Planned) bool {
		return p.Task.ID != k.Task.ID && p.State != TaskDone && (p.Task.Head == k.Scope.Head || strings.HasPrefix(p.Task.Head, k.Scope.Head+"/"))
	}) {
		return ""
	}
	stays := "The folder " + folder + " is still in your branch " + k.Into + ": "
	dirty, _, code := h.workers.Git(ctx, h.needs.Folder, "--literal-pathspecs", "status", "--porcelain", "--ignored", "--untracked-files=all", "--", folder, path.Join(path.Dir(folder), "node.json"))
	if code != 0 || dirty != "" {
		return stays + "files in it or the card above it are in no commit."
	}
	if err := h.nameless(ctx, "committed"); err != nil {
		return stays + err.Error()
	}
	gone, changed, err := h.needs.DropBranch(ctx, k.Scope)
	if len(gone)+len(changed) > 0 {
		if failed := prepare.DropTree(ctx, prepare.Git(h.workers.Git), h.needs.Folder, gone, changed); failed != nil {
			if h.needs.FollowTree != nil {
				_ = h.needs.FollowTree(ctx) // the map has lost it already
			}
			return stays + failed.Error()
		}
	}
	switch {
	case len(gone) == 0 && err != nil:
		return stays + err.Error()
	case len(gone) == 0:
		return ""
	}
	after := ""
	if err != nil {
		after = " " + err.Error()
	}
	return "The folder " + folder + ", which was new for this work, is gone from your branch " + k.Into + " too, because nothing else was put into it." + after
}
