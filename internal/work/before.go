package work

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
)

// ahead is what is known of the merge of a run before anybody orders it.
type ahead struct {
	ours, theirs string   // the two commits that writes belongs to
	writes       []string // the files it would write
	shown        []string // the InTheWay that was given out last
	told         bool     // shown counts, also when it is empty
}

// lookLong is the longest that a list of runs waits for git.
const lookLong = 3 * time.Second

// ownInWay puts into InTheWay what is there now, for each run whose work can be accepted.
// Where no click helps, Why says it. What git does not tell stays as it was saved. The
// windows ask for the runs all the time, so the number of commands does not grow with the
// runs as long as none of them has something in its way.
func (h *Head) ownInWay(all []kept) {
	ctx, cancel := context.WithTimeout(context.Background(), lookLong)
	defer cancel()
	type merge struct {
		run    *kept
		way    deliver.InTheWay
		writes []string
	}
	type place struct {
		tips, open map[string]string
		known      bool
	}
	places, folders := map[string]place{}, map[string][]merge{}
	for i := range all {
		k := &all[i]
		if k.Branch == "" || k.Newer != "" || k.Empty || k.Commit != "" && k.Files == 0 ||
			k.State != RunFinished && k.State != RunStopped && k.State != RunFailed {
			continue
		}
		p, seen := places[k.Top]
		if !seen {
			var err error
			p.tips, p.known = deliver.Tips(ctx, git.Run, k.Top)
			p.open, err = deliver.Open(ctx, git.Run, k.Top)
			p.known = p.known && err == nil
			places[k.Top] = p
		}
		into, err := deliver.Into(ctx, git.Run, k.Top, k.Into)
		ours, theirs := p.tips[into], p.tips[k.Branch]
		if !p.known || err != nil || ours == "" || theirs == "" {
			continue
		}
		writes, known := h.writes(ctx, *k, ours, theirs)
		if !known {
			continue
		}
		folder := p.open[into] // empty: no file of the user is touched
		folders[folder] = append(folders[folder], merge{k, deliver.InTheWay{Folder: folder, Into: into, Tip: ours}, writes})
	}
	for folder, merges := range folders {
		var files, own []string
		for _, m := range merges {
			files = append(files, m.writes...)
		}
		slices.Sort(files)
		known := true
		if files = slices.Compact(files); folder != "" && len(files) > 0 {
			own, known = deliver.Own(ctx, git.Run, folder, files)
		}
		if !known {
			continue
		}
		// Mostly all of them can be kept, and then nobody has to ask for each run.
		fit := len(own) > 0 && ownFiles(&deliver.InTheWay{Folder: folder, Files: own}).Fit(ctx)
		for _, m := range merges {
			for _, name := range own {
				if slices.Contains(m.writes, name) {
					m.way.Files = append(m.way.Files, name)
				}
			}
			fits := len(m.way.Files) > 0 && (fit || ownFiles(&m.way).Fit(ctx))
			if ctx.Err() != nil {
				return
			}
			m.run.InTheWay = nil
			if fits {
				m.run.InTheWay = m.way.Files
			} else if len(m.way.Files) > 0 {
				m.run.Why = strings.TrimSpace(m.run.Why + " This work also changes " + someOf(m.way.Files) +
					", and there you have changes of your own that are in no commit. Commit them or put them aside yourself before you accept it.")
			}
			h.show(m.run.ID, m.run.InTheWay)
		}
	}
}

// writes is deliver.Writes, asked once for the same two commits.
func (h *Head) writes(ctx context.Context, k kept, ours, theirs string) ([]string, bool) {
	h.looking.Lock()
	a := h.merges[k.ID]
	h.looking.Unlock()
	if a.ours == ours && a.theirs == theirs {
		return a.writes, true
	}
	files, known := deliver.Writes(ctx, git.Run, k.Top, ours, theirs)
	if known {
		h.looking.Lock()
		defer h.looking.Unlock()
		a = h.merges[k.ID]
		a.ours, a.theirs, a.writes = ours, theirs, files
		h.merges[k.ID] = a
	}
	return files, known
}

// show keeps which files of the user a run was given out with: AcceptPast touches no others.
func (h *Head) show(run string, files []string) {
	h.looking.Lock()
	defer h.looking.Unlock()
	a := h.merges[run]
	a.shown, a.told = files, true
	h.merges[run] = a
}

// shown is what show has kept, and before that what the last merge was refused for.
func (h *Head) shown(k kept) []string {
	h.looking.Lock()
	defer h.looking.Unlock()
	if a := h.merges[k.ID]; a.told {
		return a.shown
	}
	return k.InTheWay
}
