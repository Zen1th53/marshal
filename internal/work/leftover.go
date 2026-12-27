package work

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/leftover"
	"github.com/Zen1th53/marshal/internal/work/older"
)

// Leftover is what an old run still takes on the disk.
type Leftover struct {
	ID      string // for RemoveLeftovers
	tip     string // exact commit checked for reachability
	Title   string
	State   RunState // empty for a folder of no run
	Ended   time.Time
	Folder  bool  // it still has its folder
	Size    int64 // of that folder, in bytes
	Branch  string
	Merged  bool // the user's branch has all of its work, so its branch is not needed
	Commits bool // it has work that is nowhere else: without its branch that is lost
	Older   bool // it belongs to an older Marshal: show it and offer no removal
}

// earlierID is the one Leftover of an older Marshal. It has neither Folder nor Branch,
// because there is nothing that RemoveLeftovers would take away.
const earlierID = "earlier"

// earlierFolders are the work folders of an older Marshal together. They are its own:
// it finds them again when it is started again, so they are only named here.
func (h *Head) earlierFolders(ctx context.Context) Leftover {
	one := Leftover{ID: earlierID, Older: true, Title: "A work folder of the older Marshal. It stays, because it belongs to that Marshal"}
	paths := older.Folders(h.needs.Folder)
	if len(paths) > 1 {
		one.Title = strconv.Itoa(len(paths)) + " work folders of the older Marshal. They stay, because they belong to that Marshal"
	}
	for _, path := range paths {
		one.Size += leftover.Size(ctx, path)
	}
	return one
}

// Leftovers lists what old runs have left, the largest first. Runs that still run
// are not in it, nor are branches that the user brought in. The work folders of an
// older Marshal are one entry, which cannot be removed.
func (h *Head) Leftovers(ctx context.Context) ([]Leftover, error) {
	olds, err := h.everyRun()
	if err != nil {
		return nil, err
	}
	all, homes := []Leftover{}, map[string]string{}
	names := map[string]bool{}
	for _, k := range olds {
		names[k.ID] = true
		if k.Path != "" {
			homes[filepath.Dir(k.Path)] = k.Top
		}
		if one := h.leftOf(ctx, k); one.Folder || one.Branch != "" {
			if one.Folder {
				one.Size = leftover.Size(ctx, k.Path)
			}
			all = append(all, one)
		}
	}
	for _, j := range h.running() {
		names[j.id] = true
	}
	for home, top := range homes {
		for _, path := range leftover.Strays(ctx, leftover.Git(h.workers.Git), top, home, func(name string) bool { return names[name] }) {
			all = append(all, Leftover{ID: "folder:" + filepath.Base(path), Title: "A folder that was left when Marshal was cut off", Folder: true, Size: leftover.Size(ctx, path)})
		}
	}
	if one := h.earlierFolders(ctx); one.Size > 0 {
		all = append(all, one)
	}
	if ctx.Err() != nil {
		return nil, errors.New("The search was stopped.")
	}
	slices.SortStableFunc(all, func(a, b Leftover) int { return cmp.Compare(b.Size, a.Size) })
	return all, nil
}

func (h *Head) leftOf(ctx context.Context, k kept) Leftover {
	one := Leftover{ID: k.ID, Title: k.Task.Title, State: k.State, Ended: k.Ended}
	if k.State == Running || k.Brought || k.Reviewing || k.PendingSource != "" {
		return one
	}
	one.Folder = leftover.There(k.Path)
	if k.Branch == "" {
		return one
	}
	tip, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch)
	if err != nil {
		return one
	}
	one.Branch, one.tip = k.Branch, tip
	if mine, err := h.tipOf(ctx, k.Top, k.Into); err == nil {
		one.Merged = deliver.Has(ctx, deliver.Git(h.workers.Git), k.Top, tip, mine)
	}
	one.Commits = !one.Merged
	return one
}

// Removed says what RemoveLeftovers has done.
type Removed struct {
	Folders, Branches int
	Freed             int64    // bytes
	Kept              []string // one sentence for each that stayed though it was asked for
}

// RemoveLeftovers takes away the folders of the runs with these IDs, and with
// branches also their branches. A branch with work that is nowhere else goes only
// with lose, which a window must ask for by its own click. A folder with files that
// are in no commit stays. The list of runs keeps every run.
func (h *Head) RemoveLeftovers(ctx context.Context, ids []string, branches, lose bool) (Removed, error) {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return Removed{}, lockErr
	}
	defer unlock()
	var done Removed
	h.folders.Lock()
	defer h.folders.Unlock()
	olds, err := h.everyRun()
	if err != nil {
		return done, err
	}
	stays := func(title, why string) { done.Kept = append(done.Kept, "“"+title+"” "+why) }
	homes := map[string]string{}
	names := map[string]bool{}
	if slices.Contains(ids, earlierID) {
		done.Kept = append(done.Kept, "The work folders of the older Marshal stay, because they belong to that Marshal.")
	}
	for _, j := range h.running() {
		names[j.id] = true
	}
	for _, k := range olds {
		names[k.ID] = true
		if k.Path != "" {
			homes[filepath.Dir(k.Path)] = k.Top
		}
		if !slices.Contains(ids, k.ID) || ctx.Err() != nil {
			continue
		}
		one := h.leftOf(ctx, k)
		if one.Folder {
			size := leftover.Size(ctx, k.Path)
			h.clear(ctx, k)
			if leftover.There(k.Path) {
				stays(one.Title, "stays because Git could not safely remove its folder.")
				continue
			}
			done.Folders++
			done.Freed += size
		}
		if !branches || one.Branch == "" {
			continue
		}
		if k.Commit != "" && one.tip != k.Commit || k.Commit == "" && one.Commits {
			stays(one.Title, "keeps its branch because its last commit could not be matched to the saved work.")
			continue
		}
		if one.Commits && !lose {
			stays(one.Title, "keeps its branch, because its work is nowhere else.")
			continue
		}
		if leftover.Branch(ctx, leftover.Git(h.workers.Git), k.Top, one.Branch, one.tip) {
			done.Branches++
		} else {
			stays(one.Title, "keeps its branch, because it moved or is in use. Refresh the list.")
		}
	}
	for home, top := range homes {
		for _, path := range leftover.Strays(ctx, leftover.Git(h.workers.Git), top, home, func(name string) bool { return names[name] }) {
			if slices.Contains(ids, "folder:"+filepath.Base(path)) {
				size := leftover.Size(ctx, path)
				if h.workers.Clear(ctx, top, path); !leftover.There(path) {
					done.Folders++
					done.Freed += size
				} else {
					stays("A folder that was left when Marshal was cut off", "stays, because it has files that are in no commit.")
				}
			}
		}
	}
	return done, nil
}
