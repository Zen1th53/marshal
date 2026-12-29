package terminal

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What Marshal has to say that belongs to no reply: the card for it, and where that leads.

// askNotices listens to what there is to say, for as long as the window is open.
func (w *window) askNotices() {
	if w.needs.Says == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		if told := w.needs.Says(ctx); told != nil {
			for s := range told {
				w.post(func() { w.takeSaid(s) })
			}
		}
	})
}

// takenBack is the notice that was taken back last, and where it stood.
type takenBack struct {
	id string
	at int
}

// takeSaid puts one behind the others, or in the place of the one with its ID. Work that waits
// comes before what is only good to know, and what comes after a Forget before what was there.
func (w *window) takeSaid(s Said) {
	at := -1
	if s.ID != "" {
		at = slices.IndexFunc(w.notices, func(o Said) bool { return o.ID == s.ID })
	}
	back := w.vacated
	w.vacated = takenBack{}
	gone := s.Gone || strings.TrimSpace(s.Text) == "" || w.merged[s.Which]
	switch {
	case gone:
		delete(w.putAway, s.ID)
		if at < 0 {
			return
		}
		w.notices = slices.Delete(w.notices, at, at+1)
		w.vacated = takenBack{s.ID, at}
	case at >= 0:
		if w.notices[at] == s {
			return
		}
		w.notices[at] = s
	case w.putAway[s.ID]:
		return
	default:
		at = len(w.notices)
		if s.Forgotten {
			at = 0
		} else if at > 0 && w.notices[0].Forgotten { // it can be what that card promises to tell
			for at = 1; at < len(w.notices) && w.notices[at].Forgotten; at++ {
			}
		} else if s.ID != "" && s.ID == back.id { // it was taken back only to be said anew
			at = min(back.at, at)
		} else if s.Opens == SaidBranch {
			if other := slices.IndexFunc(w.notices, func(o Said) bool { return o.Opens != SaidBranch }); other >= 0 {
				at = other
			}
		}
		w.notices = slices.Insert(w.notices, at, s)
	}
	if !gone && s.Forgotten {
		w.behind, w.stale = true, true
		w.catchUp()
	}
	if p := w.page; !gone && s.Opens == SaidBranch && p != nil && p.sheet != nil && p.sheet.branchReady != nil {
		if p.waiting {
			p.sheet.branchPending = true
		} else {
			p.sheet.branchReady()
		}
	}
	if at == 0 {
		w.moved = w.now() // another card is there now, or none
	}
}

// settleWork takes the notices about work away that the user has accepted since: as it was
// brought in, or what went on from it.
func (w *window) settleWork(all []Run) {
	w.merged = map[string]bool{}
	for _, r := range all {
		for from := r.ID; r.State == RunAccepted && from != ""; {
			at := slices.IndexFunc(all, func(o Run) bool { return o.ID == from })
			if at < 0 || w.merged[all[at].Branch] {
				break
			}
			if all[at].Branch != "" {
				w.merged[all[at].Branch] = true
			}
			from = all[at].From
		}
	}
	over := func(s Said) bool { return w.merged[s.Which] }
	if len(w.notices) > 0 && over(w.notices[0]) {
		w.moved = w.now() // another card is there now, or none
	}
	w.notices = slices.DeleteFunc(w.notices, over)
}

func (w *window) saidNote(all []Said) *note {
	s := all[0]
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Good to know", Text: s.Text, More: s.More}}
	if len(all) > 1 {
		n.entry.Title += " · 1 of " + numbered("", len(all))
	}
	if label, open := w.leadsTo(s); open != nil {
		n.button(label, open)
	}
	n.button("All right", func() {
		if w.notices = w.notices[1:]; s.ID != "" {
			w.putAway[s.ID] = true
			if w.needs.PutAway != nil {
				w.later(func() func() { w.needs.PutAway(w.ctx, s.ID); return func() {} })
			}
		}
	})
	return n
}

// leadsTo is the click that opens what a card is about, nil when there is no such page here.
func (w *window) leadsTo(s Said) (string, func()) {
	closed := func() { w.page = nil }
	switch {
	case s.Opens == SaidSettings && w.needs.Settings.List != nil:
		return "Open the settings", w.openSettings
	case s.Opens == SaidBranch && w.needs.Work.Branches != nil:
		if s.Which == "" {
			return "Look at the branches", w.openBranches
		}
		return "Look at it", func() { w.openBranch(s.Which, closed) }
	}
	return "", nil
}

// openBranch shows a branch that no worker here made. When it was taken in before, its work is
// opened instead, with all that can be done with it.
func (w *window) openBranch(name string, back func()) {
	n := w.needs.Work
	var branch *Branch
	var diff *Diff
	var p *page
	read, open, held := false, -1, ""
	var look func()
	// taken opens the work that was made of the branch, if there is one.
	taken := func() func() {
		if n.Runs == nil {
			return nil
		}
		all, _ := w.runs()
		at := slices.IndexFunc(all, func(r Run) bool { return r.Branch == name && !r.GoneOn })
		if at < 0 {
			return nil
		}
		return func() {
			if w.page == p {
				w.openRun(all[at].ID, back)
			}
		}
	}
	bring := func() {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if err := n.Bring(w.ctx, name); err != nil {
				return nil, err
			}
			show := taken()
			return func() {
				w.askResults()
				w.notice = "The branch " + name + " stands among the finished work now."
				if show != nil {
					show()
				}
			}, nil
		})
	}
	p = w.openSheet(&sheet{title: "Work on a branch", wide: true, back: back, rows: func(width int) []row {
		if !read {
			return nil
		}
		rows := words(name, screen.Normal, 0, width)
		if branch == nil && held != "" {
			return append(rows, heldRows(held, look, width)...)
		}
		if branch == nil {
			return append(rows, words("This branch is not there any more, or you have all of its work.", screen.Quiet, 0, width)...)
		}
		rows = append(rows, words(branch.Title, screen.Normal, 0, width)...)
		rows = append(rows, words(strings.TrimSpace(count(branch.Ahead, "commit", "commits")+"  "+w.clock(branch.At)), screen.Quiet, 0, width)...)
		if n.Bring != nil {
			rows = append(rows, gap(), push("Take it in", bring))
			rows = append(rows, words("It stands among the finished work then, to be tested and merged. Nothing is merged by this, and the branch stays as it is.", screen.Quiet, 0, width)...)
		}
		if diff != nil {
			rows = append(append(rows, gap()), w.fileRows(diff.Files, &open, width)...)
		}
		return rows
	}})
	look = func() {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if show := taken(); show != nil {
				return show, nil
			}
			all, err := n.Branches(w.ctx)
			at := slices.IndexFunc(all, func(b Branch) bool { return b.Name == name })
			if at < 0 {
				why := ""
				if err == nil {
					why, err = w.branchesHeld()
				}
				return func() { held, read = why, err == nil }, err
			}
			var got *Diff
			if err = nil; n.BranchChanges != nil {
				var d Diff
				if d, err = n.BranchChanges(w.ctx, name); err == nil {
					got = &d
				}
			}
			return func() { branch, diff, read = &all[at], got, true }, err
		})
	}
	p.sheet.branchReady = func() {
		if branch == nil {
			look()
		}
	}
	look()
}
